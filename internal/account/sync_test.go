package account

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	gosync "sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RaoH37/rdesktop/internal/applog"
	"github.com/RaoH37/rdesktop/internal/carbonio"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// fakeRemote : une boîte avec un dossier et un message. Le token est refusé
// quand la génération du serveur a changé (mot de passe changé).
type fakeRemote struct {
	gen     int
	server  *atomic.Int32
	actions *[]string // MsgAction reçues, si non nil
	sent    *[]sentMessage
	sendErr *atomic.Value // error forcée pour SendMessage, si non nil
}

// sentMessage : message reçu par SendMessage, pièces jointes lues.
type sentMessage struct {
	msg   carbonio.OutMessage
	files map[string]string
}

func (f fakeRemote) SendMessage(_ context.Context, msg carbonio.OutMessage) error {
	if f.sendErr != nil {
		if err, ok := f.sendErr.Load().(error); ok {
			return err
		}
	}
	sm := sentMessage{msg: msg, files: map[string]string{}}
	for _, file := range msg.Files {
		r, err := file.Open()
		if err != nil {
			return err
		}
		b, _ := io.ReadAll(r)
		r.Close()
		sm.files[file.Name] = string(b)
	}
	if f.sent != nil {
		*f.sent = append(*f.sent, sm)
	}
	return nil
}

func (f fakeRemote) Folders(context.Context) ([]carbonio.Folder, error) {
	if int(f.server.Load()) != f.gen {
		return nil, carbonio.ErrAuthExpired
	}
	return []carbonio.Folder{{ID: "2", ParentID: "1", Name: "Inbox", Count: 1, ModSeq: 7}}, nil
}

func (f fakeRemote) Search(context.Context, string, int, int) (carbonio.Page, error) {
	return carbonio.Page{Messages: []carbonio.Message{{
		ID: "100", FolderID: "2", Date: time.Now(), Subject: "Bonjour", Flags: "u",
		From: carbonio.Address{Email: "bob@example.test"},
	}}}, nil
}

func (f fakeRemote) SearchIDs(context.Context, string, int, int) ([]string, bool, error) {
	return []string{"100"}, false, nil
}

const testEML = "Subject: Bonjour\r\nFrom: bob@example.test\r\n" +
	"Content-Type: multipart/mixed; boundary=B\r\n\r\n" +
	"--B\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nSalut Alice\r\n" +
	"--B\r\nContent-Type: text/plain\r\nContent-Disposition: attachment; filename=notes.txt\r\n\r\nnotes\r\n" +
	"--B--\r\n"

func (f fakeRemote) Content(_ context.Context, id string) (io.ReadCloser, error) {
	if id != "100" {
		return nil, carbonio.ErrNotFound
	}
	return io.NopCloser(strings.NewReader(testEML)), nil
}

func (f fakeRemote) MsgAction(_ context.Context, op string, ids []string, folderID string) error {
	if f.actions != nil {
		*f.actions = append(*f.actions, op+" "+strings.Join(ids, ","))
	}
	return nil
}

func (f fakeRemote) CreateFolder(_ context.Context, parentID, name string) (carbonio.Folder, error) {
	if f.actions != nil {
		*f.actions = append(*f.actions, "create "+parentID+" "+name)
	}
	return carbonio.Folder{ID: "900", ParentID: parentID, Name: name, View: "message"}, nil
}

func (f fakeRemote) Tags(context.Context) ([]carbonio.Tag, error) {
	return []carbonio.Tag{{ID: "64", Name: "Important", Color: 5}}, nil
}

func (f fakeRemote) CreateTag(_ context.Context, name, color string) (carbonio.Tag, error) {
	if f.actions != nil {
		*f.actions = append(*f.actions, "tag "+name+" "+color)
	}
	return carbonio.Tag{ID: "901", Name: name, RGB: color}, nil
}

func (f fakeRemote) RenameTag(_ context.Context, id, name string) error {
	if f.actions != nil {
		*f.actions = append(*f.actions, "rename "+id+" "+name)
	}
	return nil
}

func (f fakeRemote) SetTagColor(_ context.Context, id, color string) error {
	if f.actions != nil {
		*f.actions = append(*f.actions, "tagcolor "+id+" "+color)
	}
	return nil
}

func (f fakeRemote) DeleteTag(_ context.Context, id string) error {
	if f.actions != nil {
		*f.actions = append(*f.actions, "deltag "+id)
	}
	return nil
}

func (f fakeRemote) SetFolderColor(_ context.Context, id, color string) error {
	if f.actions != nil {
		*f.actions = append(*f.actions, "color "+id+" "+color)
	}
	return nil
}

// waitStatus attend la fin d'une passe.
func waitStatus(t *testing.T, ch <-chan appsync.Status) appsync.Status {
	t.Helper()
	for {
		select {
		case s := <-ch:
			if !s.Running {
				return s
			}
		case <-time.After(5 * time.Second):
			t.Fatal("pas de fin de passe")
		}
	}
}

func TestSessionSync(t *testing.T) {
	s, auth := newService(t)
	var tokens []string
	var gen atomic.Int32
	s.Remote = func(_ string, tok carbonio.Token, _ *slog.Logger) appsync.Remote {
		tokens = append(tokens, tok.Raw)
		return fakeRemote{gen: int(gen.Load()), server: &gen}
	}
	create(t, s, alice).Close()
	accs, _ := s.List(context.Background())

	// Déverrouillage hors ligne puis synchronisation : la connexion se fait
	// au premier appel.
	sess, err := s.Unlock(context.Background(), accs[0].ID, "pw1")
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	statuses := make(chan appsync.Status, 10)
	sess.StartSync(func(st appsync.Status) { statuses <- st }, nil, nil)
	if st := waitStatus(t, statuses); st.Err != nil {
		t.Fatal(st.Err)
	}
	if len(tokens) != 1 || tokens[0] != "tok-alice@example.test" {
		t.Fatalf("tokens = %v", tokens)
	}

	folders, err := sess.Folders(context.Background())
	if err != nil || len(folders) != 1 || folders[0].Name != "Inbox" {
		t.Fatalf("dossiers = %v, %v", folders, err)
	}
	hs, err := sess.Headers(context.Background(), "2")
	if err != nil || len(hs) != 1 || hs[0].Subject != "Bonjour" || !hs[0].Unread() {
		t.Fatalf("en-têtes = %v, %v", hs, err)
	}

	// Mot de passe changé sur le serveur : une seule tentative, pas de
	// nouvel essai à chaque passe.
	auth.mu.Lock()
	auth.passwords["alice@example.test"] = "pw2"
	before := auth.calls
	auth.mu.Unlock()
	gen.Add(1) // les anciens tokens sont refusés
	for range 2 {
		sess.SyncNow()
		if st := waitStatus(t, statuses); !errors.Is(st.Err, ErrPasswordChanged) {
			t.Fatalf("err = %v", st.Err)
		}
	}
	auth.mu.Lock()
	calls := auth.calls - before
	auth.mu.Unlock()
	if calls != 1 {
		t.Fatalf("%d tentatives de connexion, attendu 1", calls)
	}

	if err := sess.UpdatePassword(context.Background(), "pw2"); err != nil {
		t.Fatal(err)
	}
	sess.SyncNow()
	if st := waitStatus(t, statuses); st.Err != nil {
		t.Fatal(st.Err)
	}
}

func TestOpenMessage(t *testing.T) {
	s, _ := newService(t)
	var gen atomic.Int32
	s.Remote = func(string, carbonio.Token, *slog.Logger) appsync.Remote { return fakeRemote{server: &gen} }
	sess := create(t, s, alice)
	ctx := context.Background()

	// Pas encore synchronisé ni de moteur : indisponible.
	if _, err := sess.OpenMessage(ctx, "100"); !errors.Is(err, ErrBodyUnavailable) {
		t.Fatalf("err = %v", err)
	}

	statuses := make(chan appsync.Status, 10)
	sess.StartSync(func(st appsync.Status) { statuses <- st }, nil, nil)
	if st := waitStatus(t, statuses); st.Err != nil || st.Result.Bodies != 1 {
		t.Fatalf("état = %+v", st)
	}
	msg, err := sess.OpenMessage(ctx, "100")
	if err != nil {
		t.Fatal(err)
	}
	if msg.Subject != "Bonjour" || msg.Text != "Salut Alice" || len(msg.Attachments) != 1 {
		t.Fatalf("message = %+v", msg)
	}
	var buf strings.Builder
	if err := sess.SaveAttachment(ctx, "100", msg.Attachments[0].Part, &buf); err != nil || buf.String() != "notes" {
		t.Fatalf("pièce jointe = %q, %v", buf.String(), err)
	}

	// Source brute, entière puis tronquée.
	src, cut, err := sess.MessageSource(ctx, "100", 1<<20)
	if err != nil || cut || !strings.Contains(string(src), "Subject: Bonjour") {
		t.Fatalf("source = %q, %v, %v", src, cut, err)
	}
	head, cut, err := sess.MessageSource(ctx, "100", 10)
	if err != nil || !cut || string(head) != string(src[:10]) {
		t.Fatalf("source tronquée = %q, %v, %v", head, cut, err)
	}

	// Fichier altéré : erreur, pas de contenu partiel.
	path := filepath.Join(sess.Account.MailDir, "100.eml")
	raw, _ := os.ReadFile(path)
	raw[len(raw)-5] ^= 1
	os.WriteFile(path, raw, 0o600)
	if _, err := sess.OpenMessage(ctx, "100"); err == nil {
		t.Fatal("contenu altéré accepté")
	}
	if _, _, err := sess.MessageSource(ctx, "100", 1<<20); err == nil {
		t.Fatal("source altérée acceptée")
	}
}

func TestSessionActions(t *testing.T) {
	s, _ := newService(t)
	var gen atomic.Int32
	var actions []string
	s.Remote = func(string, carbonio.Token, *slog.Logger) appsync.Remote {
		return fakeRemote{server: &gen, actions: &actions}
	}
	sess := create(t, s, alice)
	ctx := context.Background()
	statuses := make(chan appsync.Status, 10)
	sess.StartSync(func(st appsync.Status) { statuses <- st }, nil, nil)
	if st := waitStatus(t, statuses); st.Err != nil {
		t.Fatal(st.Err)
	}

	// Effet local immédiat, puis envoi par la passe demandée.
	if err := sess.MarkRead(ctx, []string{"100"}, true); err != nil {
		t.Fatal(err)
	}
	if hs, _ := sess.Headers(ctx, "2"); len(hs) != 1 || hs[0].Unread() {
		t.Fatalf("en-têtes = %+v", hs)
	}
	if st := waitStatus(t, statuses); st.Err != nil || st.Result.Sent != 1 {
		t.Fatalf("état = %+v", st)
	}

	path := filepath.Join(sess.Account.MailDir, "100.eml")
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if err := sess.DeletePermanently(ctx, []string{"100"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("le .eml du message supprimé reste")
	}
	if hs, _ := sess.Headers(ctx, "2"); len(hs) != 0 {
		t.Fatalf("en-têtes = %+v", hs)
	}
	if st := waitStatus(t, statuses); st.Err != nil || st.Result.Sent != 1 {
		t.Fatalf("état = %+v", st)
	}
	if want := []string{"read 100", "delete 100"}; strings.Join(actions, "|") != strings.Join(want, "|") {
		t.Fatalf("actions = %q", actions)
	}
}

// Le journal ne contient ni email, ni objet, ni mot de passe.
func TestSessionLogHasNoPersonalData(t *testing.T) {
	s, _ := newService(t)
	var buf syncBuffer
	s.Log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var gen atomic.Int32
	s.Remote = func(string, carbonio.Token, *slog.Logger) appsync.Remote { return fakeRemote{server: &gen} }
	create(t, s, alice).Close()
	ctx := context.Background()
	accs, _ := s.List(ctx)
	if _, err := s.Unlock(ctx, accs[0].ID, "mauvais-mot-de-passe"); err == nil {
		t.Fatal("mauvais mot de passe accepté")
	}
	sess, err := s.Unlock(ctx, accs[0].ID, "pw1")
	if err != nil {
		t.Fatal(err)
	}
	statuses := make(chan appsync.Status, 10)
	sess.StartSync(func(st appsync.Status) { statuses <- st }, nil, nil)
	waitStatus(t, statuses)
	os.Remove(filepath.Join(sess.Account.MailDir, "100.eml"))
	sess.OpenMessage(ctx, "100")
	sess.Close()

	out := buf.String()
	for _, secret := range []string{"@", "Bonjour", "mauvais-mot-de-passe", "pw1", "tok-"} {
		if strings.Contains(out, secret) {
			t.Fatalf("le journal contient %q :\n%s", secret, out)
		}
	}
	for _, want := range []string{"compte créé", "err=wrong_password", "compte déverrouillé", "connecté",
		"synchronisation démarrée", "contenu téléchargé à la demande", "synchronisation arrêtée", "account=" + accs[0].ID} {
		if !strings.Contains(out, want) {
			t.Fatalf("le journal ne contient pas %q :\n%s", want, out)
		}
	}
}

// syncBuffer : bytes.Buffer utilisable depuis plusieurs goroutines.
type syncBuffer struct {
	mu  gosync.Mutex
	buf strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestDebugMode(t *testing.T) {
	s, _ := newService(t)
	logDir := t.TempDir()
	logger, closer, err := applog.Open(logDir)
	if err != nil {
		t.Fatal(err)
	}
	defer closer.Close()
	s.Log = logger
	var gen atomic.Int32
	var traces []*slog.Logger
	s.Remote = func(_ string, _ carbonio.Token, trace *slog.Logger) appsync.Remote {
		traces = append(traces, trace)
		return fakeRemote{server: &gen}
	}
	ctx := context.Background()
	sess := create(t, s, alice)
	if sess.Debug() {
		t.Fatal("mode debug actif par défaut")
	}
	statuses := make(chan appsync.Status, 10)
	sess.StartSync(func(st appsync.Status) { statuses <- st }, nil, nil)
	waitStatus(t, statuses) // passe avec changements : Info
	sess.SyncNow()
	waitStatus(t, statuses) // passe sans changement : Debug, non écrite

	if err := sess.SetDebug(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sess.TracePath()); err != nil {
		t.Fatalf("trace absente : %v", err)
	}
	sess.SyncNow()
	waitStatus(t, statuses) // passe sans changement : écrite en mode debug
	if len(traces) == 0 || !traces[0].Enabled(ctx, slog.LevelDebug) {
		t.Fatal("trace non transmise au serveur")
	}
	sess.Close()

	// Conservé d'un lancement à l'autre.
	accs, _ := s.List(ctx)
	sess, err = s.Unlock(ctx, accs[0].ID, "pw1")
	if err != nil {
		t.Fatal(err)
	}
	if !sess.Debug() {
		t.Fatal("mode debug perdu au déverrouillage")
	}
	if err := sess.SetDebug(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sess.TracePath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("trace non effacée à la désactivation")
	}
	if traces[0].Enabled(ctx, slog.LevelDebug) {
		t.Fatal("trace encore active")
	}
	sess.Close()

	out, _ := os.ReadFile(filepath.Join(logDir, applog.FileName))
	got := string(out)
	if strings.Count(got, "passe de synchronisation") != 2 || !strings.Contains(got, "level=DEBUG") ||
		!strings.Contains(got, "mode debug actif") ||
		!strings.Contains(got, "mode debug désactivé") || strings.Contains(got, "@") {
		t.Fatalf("journal = %s", got)
	}
}

func TestSessionCreateFolder(t *testing.T) {
	s, _ := newService(t)
	var actions []string
	var gen atomic.Int32
	s.Remote = func(_ string, _ carbonio.Token, _ *slog.Logger) appsync.Remote {
		return fakeRemote{gen: int(gen.Load()), server: &gen, actions: &actions}
	}
	sess := create(t, s, alice)
	ctx := context.Background()

	// Sans synchronisation lancée : pas d'accès au serveur.
	if _, err := sess.CreateFolder(ctx, "2", "Factures"); !errors.Is(err, ErrNeedsServer) {
		t.Fatalf("sans moteur : %v", err)
	}
	statuses := make(chan appsync.Status, 10)
	sess.StartSync(func(st appsync.Status) { statuses <- st }, nil, nil)
	waitStatus(t, statuses)

	for _, bad := range []string{"", "   ", "a/b", strings.Repeat("x", MaxFolderName+1)} {
		if _, err := sess.CreateFolder(ctx, "2", bad); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("%q : %v", bad, err)
		}
	}
	id, err := sess.CreateFolder(ctx, "2", "  Factures  ")
	if err != nil || id != "900" {
		t.Fatalf("création : %q %v", id, err)
	}
	if !slices.Contains(actions, "create 2 Factures") {
		t.Fatalf("requêtes = %q", actions)
	}
	folders, _ := sess.Folders(ctx)
	if !slices.ContainsFunc(folders, func(f appsync.Folder) bool { return f.ID == "900" && f.Name == "Factures" }) {
		t.Fatalf("dossier absent : %+v", folders)
	}
}

func TestSessionTags(t *testing.T) {
	s, _ := newService(t)
	var actions []string
	var gen atomic.Int32
	s.Remote = func(_ string, _ carbonio.Token, _ *slog.Logger) appsync.Remote {
		return fakeRemote{gen: int(gen.Load()), server: &gen, actions: &actions}
	}
	sess := create(t, s, alice)
	ctx := context.Background()

	if _, err := sess.CreateTag(ctx, "Factures", ""); !errors.Is(err, ErrNeedsServer) {
		t.Fatalf("sans moteur : %v", err)
	}
	statuses := make(chan appsync.Status, 10)
	sess.StartSync(func(st appsync.Status) { statuses <- st }, nil, nil)
	waitStatus(t, statuses)

	tags, err := sess.Tags(ctx)
	if err != nil || len(tags) != 1 || tags[0].Name != "Important" || tags[0].Color != "5" {
		t.Fatalf("tags = %+v, %v", tags, err)
	}
	for _, bad := range []struct{ name, color string }{
		{"", ""}, {"  ", ""}, {strings.Repeat("x", MaxTagName+1), ""}, {"Factures", "12"}, {"Factures", "#12"},
	} {
		if _, err := sess.CreateTag(ctx, bad.name, bad.color); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("%q %q : %v", bad.name, bad.color, err)
		}
	}
	id, err := sess.CreateTag(ctx, "  Factures ", "#3366CC")
	if err != nil || id != "901" || !slices.Contains(actions, "tag Factures #3366CC") {
		t.Fatalf("création : %q %v %q", id, err, actions)
	}
	tags, _ = sess.Tags(ctx)
	if !slices.ContainsFunc(tags, func(x appsync.Tag) bool { return x.ID == "901" && x.Color == "#3366CC" }) {
		t.Fatalf("tag absent : %+v", tags)
	}

	// Modification : refus immédiat d'un nom déjà pris, puis seulement ce qui change.
	if err := sess.UpdateTag(ctx, "64", " factures ", "5"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("nom déjà pris : %v", err)
	}
	if err := sess.UpdateTag(ctx, "999", "Autre", ""); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("tag absent : %v", err)
	}
	if err := sess.UpdateTag(ctx, "64", "Important", "5"); err != nil {
		t.Fatalf("sans changement : %v", err)
	}
	if n, _ := sess.PendingActions(ctx); n != 0 {
		t.Fatalf("%d actions sans changement", n)
	}
	if err := sess.UpdateTag(ctx, "64", "Urgent", "5"); err != nil {
		t.Fatal(err)
	}
	if err := sess.DeleteTag(ctx, "901"); err != nil {
		t.Fatal(err)
	}
	// Envoi par la file (le faux serveur, lui, ne change pas).
	for range 5 {
		if n, _ := sess.PendingActions(ctx); n == 0 {
			break
		}
		waitStatus(t, statuses)
	}
	if !slices.Contains(actions, "rename 64 Urgent") || !slices.Contains(actions, "deltag 901") ||
		slices.Contains(actions, "tagcolor 64 5") {
		t.Fatalf("requêtes = %q", actions)
	}
	if err := sess.DeleteTag(ctx, "901"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("double suppression : %v", err)
	}
}
