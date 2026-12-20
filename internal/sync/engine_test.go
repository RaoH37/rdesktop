package sync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/store"
	"github.com/RaoH37/rdesktop/internal/vault"
)

var now = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

// fakeServer est une boîte Carbonio en mémoire qui tient à jour i4ms et
// modseq comme le serveur.
type fakeServer struct {
	seq      int
	nextID   int
	folders  map[string]*carbonio.Folder
	messages map[string]*carbonio.Message
	tags     map[string]*carbonio.Tag

	calls       map[string]int
	expireNext  bool // le prochain appel répond ErrAuthExpired
	unreachable bool
	actionErr   map[string]error // MsgAction : erreur forcée par message
	actions     []string         // MsgAction reçues : "op id [dossier]"
	sendErr     error            // SendMessage : erreur forcée
	sent        []sentMessage    // messages envoyés
	suids       []string         // SendMessage : suid de chaque essai
}

// sentMessage : message reçu par SendMessage, pièces jointes lues.
type sentMessage struct {
	msg   carbonio.OutMessage
	files map[string]string // nom → contenu
}

func newFakeServer() *fakeServer {
	s := &fakeServer{nextID: 1000, folders: map[string]*carbonio.Folder{},
		messages: map[string]*carbonio.Message{}, tags: map[string]*carbonio.Tag{},
		calls: map[string]int{}}
	s.addFolder("2", "1", "Inbox")
	s.addFolder("5", "1", "Sent")
	return s
}

func (s *fakeServer) bump(folderIDs ...string) int {
	s.seq++
	for _, id := range folderIDs {
		if f := s.folders[id]; f != nil {
			f.ModSeq = s.seq
		}
	}
	return s.seq
}

func (s *fakeServer) addFolder(id, parent, name string) {
	s.folders[id] = &carbonio.Folder{ID: id, ParentID: parent, Name: name, View: "message"}
	s.bump()
}

func (s *fakeServer) add(folder string, age time.Duration, subject string) string {
	s.nextID++
	id := strconv.Itoa(s.nextID)
	s.messages[id] = &carbonio.Message{
		ID: id, FolderID: folder, Date: now.Add(-age), Flags: "u", Subject: subject,
		Fragment: "extrait " + subject, Size: 100,
		From: carbonio.Address{Name: "Alice", Email: "alice@example.test"},
		To:   []carbonio.Address{{Email: "bob@example.test"}},
		Rev:  s.seq + 1, ModSeq: s.bump(folder),
	}
	return id
}

func (s *fakeServer) setFlags(id, flags string) {
	m := s.messages[id]
	m.Flags = flags
	m.ModSeq = s.bump(m.FolderID)
}

func (s *fakeServer) move(id, folder string) {
	m := s.messages[id]
	old := m.FolderID
	m.FolderID = folder
	m.ModSeq = s.bump(old, folder)
}

func (s *fakeServer) remove(id string) {
	m := s.messages[id]
	delete(s.messages, id)
	s.bump(m.FolderID)
}

func (s *fakeServer) removeFolder(id string) {
	for mid, m := range s.messages {
		if m.FolderID == id {
			delete(s.messages, mid)
		}
	}
	delete(s.folders, id)
	s.bump()
}

func (s *fakeServer) check(name string) error {
	s.calls[name]++
	if s.unreachable {
		return carbonio.ErrUnreachable
	}
	if s.expireNext {
		s.expireNext = false
		return carbonio.ErrAuthExpired
	}
	return nil
}

func (s *fakeServer) Folders(ctx context.Context) ([]carbonio.Folder, error) {
	if err := s.check("Folders"); err != nil {
		return nil, err
	}
	var out []carbonio.Folder
	for _, f := range s.folders {
		c := *f
		c.Count = 0
		for _, m := range s.messages {
			if m.FolderID == f.ID {
				c.Count++
			}
		}
		out = append(out, c)
	}
	return out, nil
}

var queryRE = regexp.MustCompile(`^inid:"([^"]+)"(?: modseq:>(\d+))?$`)

func (s *fakeServer) match(query string) []*carbonio.Message {
	sub := queryRE.FindStringSubmatch(query)
	if sub == nil {
		panic("requête inattendue : " + query)
	}
	since, _ := strconv.Atoi(sub[2])
	var out []*carbonio.Message
	for _, m := range s.messages {
		if m.FolderID == sub[1] && m.ModSeq > since {
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date.After(out[j].Date) })
	return out
}

func page[T any](all []T, offset, limit int) ([]T, bool) {
	if offset >= len(all) {
		return nil, false
	}
	end := min(offset+limit, len(all))
	return all[offset:end], end < len(all)
}

func (s *fakeServer) Search(ctx context.Context, query string, offset, limit int) (carbonio.Page, error) {
	if err := s.check("Search"); err != nil {
		return carbonio.Page{}, err
	}
	ms, more := page(s.match(query), offset, limit)
	p := carbonio.Page{More: more}
	for _, m := range ms {
		hit := *m
		hit.Cc = nil // comme Carbonio : pas de Cc dans une recherche (seulement dans le .eml)
		p.Messages = append(p.Messages, hit)
	}
	return p, nil
}

func (s *fakeServer) SearchIDs(ctx context.Context, query string, offset, limit int) ([]string, bool, error) {
	if err := s.check("SearchIDs"); err != nil {
		return nil, false, err
	}
	ms, more := page(s.match(query), offset, limit)
	var ids []string
	for _, m := range ms {
		ids = append(ids, m.ID)
	}
	return ids, more, nil
}

func (s *fakeServer) Content(ctx context.Context, id string) (io.ReadCloser, error) {
	if err := s.check("Content"); err != nil {
		return nil, err
	}
	m, ok := s.messages[id]
	if !ok {
		return nil, carbonio.ErrNotFound
	}
	head := "Subject: " + m.Subject + "\r\n"
	for _, a := range m.Cc {
		head += "Cc: " + (&mail.Address{Name: a.Name, Address: a.Email}).String() + "\r\n"
	}
	return io.NopCloser(strings.NewReader(head + "\r\ncorps " + id)), nil
}

func (s *fakeServer) CreateFolder(ctx context.Context, parentID, name string) (carbonio.Folder, error) {
	if err := s.check("CreateFolder"); err != nil {
		return carbonio.Folder{}, err
	}
	if s.folders[parentID] == nil && parentID != "1" {
		return carbonio.Folder{}, &carbonio.ServerError{Code: "mail.NO_SUCH_FOLDER"}
	}
	for _, f := range s.folders {
		if f.ParentID == parentID && strings.EqualFold(f.Name, name) {
			return carbonio.Folder{}, fmt.Errorf("%w: doublon", carbonio.ErrAlreadyExists)
		}
	}
	s.nextID++
	id := strconv.Itoa(s.nextID)
	s.addFolder(id, parentID, name)
	return *s.folders[id], nil
}

func (s *fakeServer) Tags(ctx context.Context) ([]carbonio.Tag, error) {
	if err := s.check("Tags"); err != nil {
		return nil, err
	}
	var out []carbonio.Tag
	for _, t := range s.tags {
		out = append(out, *t)
	}
	return out, nil
}

func (s *fakeServer) CreateTag(ctx context.Context, name, color string) (carbonio.Tag, error) {
	if err := s.check("CreateTag"); err != nil {
		return carbonio.Tag{}, err
	}
	for _, t := range s.tags {
		if strings.EqualFold(t.Name, name) {
			return carbonio.Tag{}, fmt.Errorf("%w: doublon", carbonio.ErrAlreadyExists)
		}
	}
	s.nextID++
	t := &carbonio.Tag{ID: strconv.Itoa(s.nextID), Name: name}
	if strings.HasPrefix(color, "#") {
		t.RGB = color
	} else {
		t.Color, _ = strconv.Atoi(color)
	}
	s.tags[t.ID] = t
	return *t, nil
}

func (s *fakeServer) tagAction(id, what string) (*carbonio.Tag, error) {
	if err := s.check("TagAction"); err != nil {
		return nil, err
	}
	s.actions = append(s.actions, strings.TrimSpace("tag "+what+" "+id))
	if err := s.actionErr[id]; err != nil {
		return nil, err
	}
	t := s.tags[id]
	if t == nil {
		return nil, carbonio.ErrNotFound
	}
	return t, nil
}

func (s *fakeServer) RenameTag(ctx context.Context, id, name string) error {
	t, err := s.tagAction(id, "rename")
	if err != nil {
		return err
	}
	for _, o := range s.tags {
		if o.ID != id && strings.EqualFold(o.Name, name) {
			return &carbonio.ServerError{Code: "mail.ALREADY_EXISTS"}
		}
	}
	t.Name = name
	return nil
}

func (s *fakeServer) SetTagColor(ctx context.Context, id, color string) error {
	t, err := s.tagAction(id, "color")
	if err != nil {
		return err
	}
	t.Color, t.RGB = 0, ""
	if strings.HasPrefix(color, "#") {
		t.RGB = color
	} else if color != "" {
		t.Color, _ = strconv.Atoi(color)
	}
	return nil
}

func (s *fakeServer) DeleteTag(ctx context.Context, id string) error {
	if _, err := s.tagAction(id, "delete"); err != nil {
		return err
	}
	delete(s.tags, id)
	return nil
}

func (s *fakeServer) SetFolderColor(ctx context.Context, id, color string) error {
	if err := s.check("FolderAction"); err != nil {
		return err
	}
	s.actions = append(s.actions, strings.TrimSpace("color "+id+" "+color))
	if err := s.actionErr[id]; err != nil {
		return err
	}
	f := s.folders[id]
	if f == nil {
		return carbonio.ErrNotFound
	}
	f.Color, f.RGB = 0, ""
	if strings.HasPrefix(color, "#") {
		f.RGB = color
	} else if color != "" {
		f.Color, _ = strconv.Atoi(color)
	}
	return nil // couleur : métadonnée du dossier, i4ms ne change pas
}

func (s *fakeServer) SendMessage(ctx context.Context, msg carbonio.OutMessage) error {
	if err := s.check("SendMessage"); err != nil {
		return err
	}
	s.suids = append(s.suids, msg.SendUID)
	sm := sentMessage{msg: msg, files: map[string]string{}}
	for _, f := range msg.Files {
		r, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return err
		}
		if int64(len(b)) != f.Size {
			return fmt.Errorf("taille %d, annoncée %d", len(b), f.Size)
		}
		sm.files[f.Name] = string(b)
	}
	if s.sendErr != nil {
		return s.sendErr
	}
	s.sent = append(s.sent, sm)
	s.add("5", 0, msg.Subject) // copie dans « Envoyés »
	if m := s.messages[msg.OrigID]; m != nil && msg.ReplyType != "" {
		s.setFlags(m.ID, m.Flags+msg.ReplyType)
	}
	return nil
}

func (s *fakeServer) MsgAction(ctx context.Context, op string, ids []string, folderID string) error {
	if err := s.check("MsgAction"); err != nil {
		return err
	}
	for _, id := range ids {
		s.actions = append(s.actions, strings.TrimSpace(op+" "+id+" "+folderID))
		if err := s.actionErr[id]; err != nil {
			return err
		}
		m, ok := s.messages[id]
		if !ok {
			return carbonio.ErrNotFound
		}
		switch op {
		case "read", "!read", "flag", "!flag":
			c, set := "u", op == "!read"
			if strings.HasSuffix(op, "flag") {
				c, set = "f", op == "flag"
			}
			flags := strings.ReplaceAll(m.Flags, c, "")
			if set {
				flags += c
			}
			s.setFlags(id, flags)
		case "move", "trash":
			if op == "trash" {
				folderID = "3"
			}
			if s.folders[folderID] == nil {
				return &carbonio.ServerError{Code: "mail.NO_SUCH_FOLDER"}
			}
			s.move(id, folderID)
		case "delete":
			s.remove(id)
		default:
			return fmt.Errorf("op %q", op)
		}
	}
	return nil
}

type fixture struct {
	srv      *fakeServer
	engine   *Engine
	connects []bool // valeur de renew à chaque connexion
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	v, _, err := vault.Create("pw", 1000)
	if err != nil {
		t.Fatal(err)
	}
	mb, err := store.OpenMailbox(filepath.Join(dir, "account.db"), v.DatabaseKey())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mb.Close() })
	mailDir := filepath.Join(dir, "mail")
	os.Mkdir(mailDir, 0o700)

	f := &fixture{srv: newFakeServer()}
	f.engine = &Engine{
		Mailbox: mb, Vault: v, MailDir: mailDir, BodyDays: 30, PageSize: 100,
		Now: func() time.Time { return now },
		Connect: func(ctx context.Context, renew bool) (Remote, error) {
			f.connects = append(f.connects, renew)
			return f.srv, nil
		},
	}
	return f
}

func (f *fixture) run(t *testing.T) Result {
	t.Helper()
	res, err := f.engine.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// assertSame vérifie que la base locale reflète le serveur (dossier,
// drapeaux, objet de chaque message).
func (f *fixture) assertSame(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	want, got := map[string]string{}, map[string]string{}
	for _, m := range f.srv.messages {
		want[m.ID] = m.FolderID + "|" + m.Flags + "|" + m.Subject
	}
	folders, err := LoadFolders(ctx, f.engine.Mailbox)
	if err != nil {
		t.Fatal(err)
	}
	if len(folders) != len(f.srv.folders) {
		t.Fatalf("%d dossiers locaux, %d sur le serveur", len(folders), len(f.srv.folders))
	}
	for _, fo := range folders {
		if fo.Name != f.srv.folders[fo.ID].Name {
			t.Fatalf("dossier %s : nom %q", fo.ID, fo.Name)
		}
		hs, err := LoadHeaders(ctx, f.engine.Mailbox, fo.ID)
		if err != nil {
			t.Fatal(err)
		}
		for i, h := range hs {
			got[h.ID] = h.FolderID + "|" + h.Flags + "|" + h.Subject
			if i > 0 && h.Date.After(hs[i-1].Date) {
				t.Fatal("en-têtes mal triés")
			}
		}
	}
	if fmt.Sprint(want) != fmt.Sprint(got) {
		t.Fatalf("base locale différente du serveur\nserveur : %v\nlocal   : %v", want, got)
	}
}

func TestFirstSync(t *testing.T) {
	f := newFixture(t)
	for i := range 250 { // 3 pages
		f.srv.add("2", time.Duration(i)*time.Hour, fmt.Sprintf("objet %d", i))
	}
	recent := f.srv.add("5", time.Hour, "envoyé récent")
	old := f.srv.add("5", 60*24*time.Hour, "envoyé ancien")

	res := f.run(t)
	f.assertSame(t)
	if res.Updated != 252 {
		t.Fatalf("en-têtes = %d", res.Updated)
	}
	// 30 jours : 30*24 > 249 h, donc les 250 de Inbox + 1 récent.
	if res.Bodies != 251 || res.BodyErrors != 0 {
		t.Fatalf("contenus = %d, erreurs = %d", res.Bodies, res.BodyErrors)
	}

	ctx := context.Background()
	mb, v := f.engine.Mailbox, f.engine.Vault
	if m, _ := mb.GetMessage(ctx, old); m.HasBody() {
		t.Fatal("contenu d'un message ancien téléchargé")
	}
	if m, _ := mb.GetMessage(ctx, recent); !m.HasBody() {
		t.Fatal("contenu d'un message récent absent")
	}

	// Sur disque : rien en clair. En lecture : le .eml d'origine.
	raw, err := os.ReadFile(emlPath(f.engine.MailDir, recent))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("envoyé récent")) || bytes.Contains(raw, []byte("corps")) {
		t.Fatal("le .eml est stocké en clair")
	}
	r, err := OpenBody(v, f.engine.MailDir, recent)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(r)
	r.Close()
	if string(body) != "Subject: envoyé récent\r\n\r\ncorps "+recent {
		t.Fatalf("contenu = %q", body)
	}
	// La base (et son journal WAL) est chiffrée en entier.
	for _, name := range []string{"account.db", "account.db-wal"} {
		raw, _ := os.ReadFile(filepath.Join(filepath.Dir(f.engine.MailDir), name))
		if bytes.Contains(raw, []byte("envoyé récent")) || bytes.Contains(raw, []byte("alice@example.test")) {
			t.Fatalf("en-tête en clair dans %s", name)
		}
	}
	if m, _ := mb.GetMessage(ctx, recent); m.Subject != "envoyé récent" {
		t.Fatalf("objet relu : %q", m.Subject)
	}
	if _, err := OpenBody(v, f.engine.MailDir, old); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("contenu absent : %v", err)
	}
}

func TestIncrementalSync(t *testing.T) {
	f := newFixture(t)
	a := f.srv.add("2", time.Hour, "a")
	b := f.srv.add("2", 2*time.Hour, "b")
	c := f.srv.add("2", 3*time.Hour, "c")
	d := f.srv.add("5", 4*time.Hour, "d")
	f.run(t)

	// Sans changement : seul GetFolderRequest part.
	f.srv.calls = map[string]int{}
	res := f.run(t)
	if f.srv.calls["Search"]+f.srv.calls["SearchIDs"]+f.srv.calls["Content"] != 0 || res != (Result{}) {
		t.Fatalf("appels sans changement = %v, résultat %+v", f.srv.calls, res)
	}

	f.srv.addFolder("257", "2", "Projets")
	e := f.srv.add("2", 0, "e")
	f.srv.setFlags(a, "f")
	f.srv.move(b, "257")
	f.srv.remove(c)
	f.srv.remove(d)

	f.srv.calls = map[string]int{}
	res = f.run(t)
	f.assertSame(t)
	if res.Deleted != 2 || res.Bodies != 1 {
		t.Fatalf("résultat = %+v", res)
	}
	// Le déplacement garde le contenu déjà téléchargé.
	if m, _ := f.engine.Mailbox.GetMessage(context.Background(), b); !m.HasBody() || m.FolderID != "257" {
		t.Fatalf("message déplacé = %+v", m)
	}
	for _, id := range []string{c, d} {
		if _, err := os.Stat(emlPath(f.engine.MailDir, id)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("le .eml du message supprimé %s reste", id)
		}
	}
	if _, err := os.Stat(emlPath(f.engine.MailDir, e)); err != nil {
		t.Fatal(err)
	}
}

func TestFolderRemoved(t *testing.T) {
	f := newFixture(t)
	f.srv.addFolder("257", "2", "Projets")
	id := f.srv.add("257", time.Hour, "x")
	f.srv.add("2", time.Hour, "y")
	f.run(t)

	f.srv.removeFolder("257")
	f.run(t)
	f.assertSame(t)
	if _, err := os.Stat(emlPath(f.engine.MailDir, id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("le .eml d'un dossier supprimé reste")
	}
}

// Un message manquant localement sans que i4ms ait changé (pagination
// décalée pendant un parcours) est rattrapé grâce au nombre de messages.
func TestMissingMessageRecovered(t *testing.T) {
	f := newFixture(t)
	id := f.srv.add("2", time.Hour, "a")
	f.srv.add("2", 2*time.Hour, "b")
	f.run(t)

	if _, err := f.engine.Mailbox.DeleteMessages(context.Background(), []string{id}); err != nil {
		t.Fatal(err)
	}
	f.run(t)
	f.assertSame(t)
}

func TestAuthExpiredReconnects(t *testing.T) {
	f := newFixture(t)
	f.srv.add("2", time.Hour, "a")
	f.run(t)

	f.srv.expireNext = true
	f.srv.add("2", 0, "b")
	f.run(t)
	f.assertSame(t)
	if !slices.Equal(f.connects, []bool{false, true}) {
		t.Fatalf("connexions = %v", f.connects)
	}
}

func TestUnreachableThenResume(t *testing.T) {
	f := newFixture(t)
	f.srv.add("2", time.Hour, "a")
	f.srv.unreachable = true
	if _, err := f.engine.Run(context.Background()); !errors.Is(err, carbonio.ErrUnreachable) {
		t.Fatalf("err = %v", err)
	}
	f.srv.unreachable = false
	f.run(t)
	f.assertSame(t)
}

func TestLoopReportsStatus(t *testing.T) {
	f := newFixture(t)
	f.srv.add("2", time.Hour, "a")
	changed := make(chan struct{}, 10)
	f.engine.OnChange = func() { changed <- struct{}{} }

	ctx, cancel := context.WithCancel(context.Background())
	statuses := make(chan Status, 10)
	done := make(chan struct{})
	go func() {
		f.engine.Loop(ctx, Every(time.Hour), func(s Status) { statuses <- s })
		close(done)
	}()
	if s := <-statuses; !s.Running {
		t.Fatalf("premier état = %+v", s)
	}
	s := <-statuses
	if s.Running || s.Err != nil || !s.LastSync.Equal(now) || s.Result.Updated != 1 {
		t.Fatalf("état après la passe = %+v", s)
	}
	select {
	case <-changed:
	default:
		t.Fatal("OnChange non appelé")
	}
	cancel()
	<-done
}

func TestFetchBodyOnDemand(t *testing.T) {
	f := newFixture(t)
	old := f.srv.add("2", 90*24*time.Hour, "ancien")
	f.run(t)
	ctx := context.Background()
	if _, err := OpenBody(f.engine.Vault, f.engine.MailDir, old); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("contenu ancien présent : %v", err)
	}
	if err := f.engine.FetchBody(ctx, old); err != nil {
		t.Fatal(err)
	}
	r, err := OpenBody(f.engine.Vault, f.engine.MailDir, old)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r)
	r.Close()
	if !strings.Contains(string(b), "corps "+old) {
		t.Fatalf("contenu = %q", b)
	}
	if m, _ := f.engine.Mailbox.GetMessage(ctx, old); !m.HasBody() {
		t.Fatal("contenu non enregistré en base")
	}

	f.srv.remove(old)
	other := f.srv.add("2", 100*24*time.Hour, "x")
	f.run(t)
	f.srv.remove(other) // supprimé sur le serveur, pas encore localement
	if err := f.engine.FetchBody(ctx, other); !errors.Is(err, carbonio.ErrNotFound) {
		t.Fatalf("message supprimé : %v", err)
	}
}

func TestFolderReadOrder(t *testing.T) {
	ids := []string{"10", "3", "257", "2", "zid:1", "6", "4", "5", "300"}
	slices.SortStableFunc(ids, compareFolders)
	want := []string{"2", "5", "6", "10", "257", "300", "3", "4", "zid:1"}
	if !slices.Equal(ids, want) {
		t.Fatalf("ordre = %v, attendu %v", ids, want)
	}
}

// À la première synchronisation, l'UI voit les dossiers avant tout en-tête,
// puis la Réception complète avant les autres dossiers.
func TestOnChangeProgressive(t *testing.T) {
	f := newFixture(t)
	f.srv.addFolder("10", "1", "Projets") // "10" < "2" en ordre de texte
	for i := range 3 {
		f.srv.add("2", time.Duration(i+1)*time.Hour, fmt.Sprint("r", i))
		f.srv.add("10", time.Duration(i+1)*time.Hour, fmt.Sprint("p", i))
	}
	f.engine.PageSize = 2
	f.engine.BodyDays = 0
	f.engine.NotifyEvery = time.Nanosecond

	type snap struct{ folders, inbox, other int }
	var snaps []snap
	ctx := context.Background()
	f.engine.OnChange = func() {
		folders, err := f.engine.Mailbox.ListFolders(ctx)
		if err != nil {
			t.Fatal(err)
		}
		inbox, _ := f.engine.Mailbox.CountMessages(ctx, "2")
		other, _ := f.engine.Mailbox.CountMessages(ctx, "10")
		snaps = append(snaps, snap{len(folders), inbox, other})
	}
	f.run(t)

	if len(snaps) < 3 {
		t.Fatalf("OnChange appelé %d fois : %+v", len(snaps), snaps)
	}
	if s := snaps[0]; s.folders != 3 || s.inbox != 0 || s.other != 0 {
		t.Fatalf("premier OnChange = %+v, attendu les dossiers seuls", s)
	}
	inboxFirst := slices.ContainsFunc(snaps, func(s snap) bool { return s.inbox == 3 && s.other == 0 })
	if !inboxFirst {
		t.Fatalf("Réception pas lue en premier : %+v", snaps)
	}
	if s := snaps[len(snaps)-1]; s.inbox != 3 || s.other != 3 {
		t.Fatalf("dernier OnChange = %+v", s)
	}
}

// Un nouvel intervalle s'applique à l'attente en cours, sans lancer de passe
// s'il n'est pas encore écoulé.
func TestLoopReschedule(t *testing.T) {
	f := newFixture(t)
	var interval atomic.Int64
	interval.Store(int64(time.Hour))
	resched := make(chan struct{}, 1)
	sch := Schedule{Interval: func() time.Duration { return time.Duration(interval.Load()) }, Reschedule: resched}

	ctx, cancel := context.WithCancel(context.Background())
	statuses := make(chan Status, 10)
	done := make(chan struct{})
	go func() {
		f.engine.Loop(ctx, sch, func(s Status) { statuses <- s })
		close(done)
	}()
	defer func() { cancel(); <-done }()
	<-statuses // début de la première passe
	<-statuses // fin

	interval.Store(int64(2 * time.Hour)) // plus long : rien ne doit partir
	resched <- struct{}{}
	select {
	case s := <-statuses:
		t.Fatalf("passe inattendue : %+v", s)
	case <-time.After(50 * time.Millisecond):
	}

	interval.Store(int64(time.Millisecond)) // déjà écoulé : passe tout de suite
	resched <- struct{}{}
	select {
	case s := <-statuses:
		if !s.Running {
			t.Fatalf("état = %+v", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pas de passe après le nouvel intervalle")
	}
}

// OnFolder suit les dossiers lus dans l'ordre, puis "" ; rien si aucun
// dossier n'a changé.
func TestOnFolder(t *testing.T) {
	f := newFixture(t)
	f.srv.addFolder("10", "1", "Projets")
	f.srv.add("2", time.Hour, "a")
	f.srv.add("10", time.Hour, "b")
	var calls []string
	f.engine.OnFolder = func(id string) { calls = append(calls, id) }
	f.run(t)
	// "5" (Envoyés) : vide et inchangé, pas lu.
	if want := []string{"2", "10", ""}; !slices.Equal(calls, want) {
		t.Fatalf("OnFolder = %q, attendu %q", calls, want)
	}

	calls = nil
	f.run(t)
	if len(calls) != 0 {
		t.Fatalf("passe sans changement : OnFolder = %q", calls)
	}

	f.srv.add("10", time.Hour, "c")
	f.run(t)
	if want := []string{"10", ""}; !slices.Equal(calls, want) {
		t.Fatalf("un dossier modifié : OnFolder = %q, attendu %q", calls, want)
	}
}

// La couleur des dossiers suit celle du serveur (index ou RGB), chiffrée en base.
func TestFolderColor(t *testing.T) {
	f := newFixture(t)
	f.srv.addFolder("10", "1", "Projets")
	f.srv.folders["10"].Color = 5
	f.srv.folders["5"].RGB = "#3366CC"
	f.run(t)

	colors := func() map[string]string {
		fs, err := LoadFolders(context.Background(), f.engine.Mailbox)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]string{}
		for _, x := range fs {
			m[x.ID] = x.Color
		}
		return m
	}
	if got := colors(); got["2"] != "" || got["10"] != "5" || got["5"] != "#3366CC" {
		t.Fatalf("couleurs = %v", got)
	}

	// Changement de couleur seul : pas de changement de i4ms, repris quand même.
	f.srv.folders["10"].Color = 0
	f.srv.folders["10"].RGB = "#00AA00"
	f.run(t)
	if got := colors(); got["10"] != "#00AA00" {
		t.Fatalf("après changement : %v", got)
	}

}

// Création d'un dossier : sur le serveur d'abord, puis tout de suite en base ;
// la passe suivante ne change rien de plus.
func TestCreateFolder(t *testing.T) {
	f := newFixture(t)
	f.run(t)
	ctx := context.Background()

	id, err := f.engine.CreateFolder(ctx, "2", "Factures")
	if err != nil {
		t.Fatal(err)
	}
	fs, _ := LoadFolders(ctx, f.engine.Mailbox)
	found := false
	for _, x := range fs {
		if x.ID == id && x.ParentID == "2" && x.Name == "Factures" {
			found = true
		}
	}
	if !found {
		t.Fatalf("dossier %s absent de la base : %+v", id, fs)
	}
	f.run(t)
	f.assertSame(t)

	if _, err := f.engine.CreateFolder(ctx, "2", "factures"); !errors.Is(err, carbonio.ErrAlreadyExists) {
		t.Fatalf("doublon : %v", err)
	}
	f.srv.unreachable = true
	if _, err := f.engine.CreateFolder(ctx, "2", "Hors ligne"); !errors.Is(err, carbonio.ErrUnreachable) {
		t.Fatalf("hors ligne : %v", err)
	}
	fs2, _ := LoadFolders(ctx, f.engine.Mailbox)
	if len(fs2) != len(fs) {
		t.Fatal("dossier créé localement sans le serveur")
	}
}

// Tags : la liste locale suit celle du serveur (ajout, changement, suppression),
// noms et couleurs chiffrés ; un tag créé est en base tout de suite.
func TestTags(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.srv.tags["64"] = &carbonio.Tag{ID: "64", Name: "Important", Color: 5, Unread: 1, Count: 2}
	f.srv.tags["65"] = &carbonio.Tag{ID: "65", Name: "Perso", RGB: "#00AA00"}
	f.run(t)

	load := func() map[string]Tag {
		t.Helper()
		tags, err := LoadTags(ctx, f.engine.Mailbox)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Tag{}
		for _, x := range tags {
			out[x.ID] = x
		}
		return out
	}
	got := load()
	if len(got) != 2 || got["64"] != (Tag{ID: "64", Name: "Important", Color: "5", Unread: 1, Count: 2}) ||
		got["65"].Color != "#00AA00" {
		t.Fatalf("tags = %+v", got)
	}

	delete(f.srv.tags, "65")
	f.srv.tags["64"].Name = "Urgent"
	f.run(t)
	if got := load(); len(got) != 1 || got["64"].Name != "Urgent" {
		t.Fatalf("tags = %+v", got)
	}

	id, err := f.engine.CreateTag(ctx, "Factures", "#3366CC")
	if err != nil {
		t.Fatal(err)
	}
	if got := load(); got[id].Name != "Factures" || got[id].Color != "#3366CC" {
		t.Fatalf("tag créé absent : %+v", got)
	}
	if _, err := f.engine.CreateTag(ctx, "factures", ""); !errors.Is(err, carbonio.ErrAlreadyExists) {
		t.Fatalf("doublon : %v", err)
	}
	f.srv.unreachable = true
	if _, err := f.engine.CreateTag(ctx, "Hors ligne", ""); !errors.Is(err, carbonio.ErrUnreachable) {
		t.Fatalf("hors ligne : %v", err)
	}
	if got := load(); len(got) != 2 {
		t.Fatalf("tag créé localement sans le serveur : %+v", got)
	}
}

// Tags d'un message : ID dans l'ordre du serveur, jusqu'à l'en-tête affiché.
func TestHeaderTags(t *testing.T) {
	f := newFixture(t)
	tagged := f.srv.add("2", time.Hour, "tagué")
	f.srv.messages[tagged].Tags = "65,64"
	f.srv.add("2", 2*time.Hour, "sans tag")
	f.run(t)
	hs, err := LoadHeaders(context.Background(), f.engine.Mailbox, "2")
	if err != nil {
		t.Fatal(err)
	}
	if len(hs) != 2 || !slices.Equal(hs[0].Tags, []string{"65", "64"}) || hs[1].Tags != nil {
		t.Fatalf("tags = %q / %q", hs[0].Tags, hs[1].Tags)
	}

	// Vue d'un tag : tous dossiers, sauf la corbeille.
	sent := f.srv.add("5", 30*time.Minute, "envoyé tagué")
	f.srv.messages[sent].Tags = "64"
	f.srv.addFolder("3", "1", "Trash")
	trashed := f.srv.add("3", 10*time.Minute, "corbeille taguée")
	f.srv.messages[trashed].Tags = "64"
	f.run(t)
	th, err := LoadTagHeaders(context.Background(), f.engine.Mailbox, "64")
	if err != nil {
		t.Fatal(err)
	}
	if len(th) != 2 || th[0].ID != sent || th[0].Subject != "envoyé tagué" || th[1].ID != tagged {
		t.Fatalf("tag 64 = %+v", th)
	}
}

// Cc : absents des recherches (comme sur Carbonio), lus dans le .eml dès le
// téléchargement ; .eml déjà présents relus une fois ; révision changée : relus.
func TestCcFromEML(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	carol := carbonio.Address{Name: "Carol Dupont", Email: "carol@example.test"}
	recent := f.srv.add("2", time.Hour, "récent")
	old := f.srv.add("2", 90*24*time.Hour, "ancien")
	plain := f.srv.add("2", 2*time.Hour, "sans copie")
	f.srv.messages[recent].Cc = []carbonio.Address{carol, {Email: "dan@example.test"}}
	f.srv.messages[old].Cc = []carbonio.Address{carol}
	f.run(t)

	cc := func(id string) []Address {
		t.Helper()
		hs, err := LoadHeaders(ctx, f.engine.Mailbox, "2")
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hs {
			if h.ID == id {
				return h.Cc
			}
		}
		t.Fatalf("message %s absent", id)
		return nil
	}
	if got := cc(recent); len(got) != 2 || got[0] != carol {
		t.Fatalf("Cc du message récent = %+v", got)
	}
	if got := cc(old); got != nil {
		t.Fatalf("Cc sans .eml = %+v", got)
	}
	if m, _ := f.engine.Mailbox.GetMessage(ctx, plain); m.Cc == nil || cc(plain) != nil {
		t.Fatal("message sans copie : .eml non marqué comme lu")
	}
	if err := f.engine.FetchBody(ctx, old); err != nil {
		t.Fatal(err)
	}
	if got := cc(old); len(got) != 1 || got[0] != carol {
		t.Fatalf("Cc après téléchargement à la demande = %+v", got)
	}

	// .eml téléchargé avant la colonne cc : relu à la passe suivante.
	if _, err := f.engine.Mailbox.SQL().Exec(`UPDATE messages SET cc = NULL WHERE id = ?`, recent); err != nil {
		t.Fatal(err)
	}
	if cc(recent) != nil {
		t.Fatal("Cc encore présents")
	}
	f.run(t)
	if got := cc(recent); len(got) != 2 {
		t.Fatalf("Cc relus = %+v", got)
	}
}
