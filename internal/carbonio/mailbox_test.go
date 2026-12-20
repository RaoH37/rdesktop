package carbonio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// mailServer simule un serveur Carbonio : SOAP sur /service/soap (réponse
// choisie selon la requête) et REST sur /service/home.
type mailServer struct {
	t       *testing.T
	soap    map[string]string // nom de requête → fichier de testdata
	status  int               // code HTTP des réponses SOAP (200 par défaut)
	last    map[string]any    // contenu de la dernière requête SOAP
	cookie  string            // cookie reçu par le dernier appel REST
	restURL string            // dernière URL REST
	uploads []upload          // fichiers reçus par /service/upload
	tooBig  bool              // /service/upload répond 413
}

// upload : fichier reçu par le serveur d'upload.
type upload struct {
	contentType string
	length      int64 // Content-Length (-1 : envoi par morceaux)
	body        string
}

func newMailServer(t *testing.T) (*mailServer, *httptest.Server) {
	ms := &mailServer{t: t, soap: map[string]string{}, status: 200}
	srv := httptest.NewServer(ms)
	t.Cleanup(srv.Close)
	return ms, srv
}

func (ms *mailServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/service/home/") {
		ms.restURL = r.URL.RequestURI()
		if c, err := r.Cookie("ZM_AUTH_TOKEN"); err == nil {
			ms.cookie = c.Value
		}
		switch r.URL.Query().Get("id") {
		case "512":
			io.WriteString(w, "From: alice@example.test\r\nSubject: test\r\n\r\ncorps\r\n")
		case "401":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
		return
	}
	if r.URL.Path == "/service/upload" {
		body, _ := io.ReadAll(r.Body)
		if ms.tooBig {
			io.WriteString(w, "413,'null'")
			return
		}
		ms.uploads = append(ms.uploads, upload{r.Header.Get("Content-Type"), r.ContentLength, string(body)})
		fmt.Fprintf(w, `200,'null',[{"aid":"aid-%d"}]`, len(ms.uploads))
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var env struct{ Body map[string]map[string]any }
	json.Unmarshal(raw, &env)
	for name, content := range env.Body {
		ms.last = content
		file, ok := ms.soap[name]
		if !ok {
			ms.t.Errorf("requête inattendue %s", name)
			w.WriteHeader(500)
			return
		}
		body, err := os.ReadFile("testdata/" + file)
		if err != nil {
			ms.t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(ms.status)
		w.Write(body)
	}
}

func testMailbox(srv *httptest.Server) *Mailbox {
	c := &Client{HTTP: srv.Client()}
	return c.Mailbox(srv.URL+"/service/soap", Token{Raw: "tok123"}, nil)
}

func TestFolders(t *testing.T) {
	ms, srv := newMailServer(t)
	ms.soap["GetFolderRequest"] = "getfolder.json"

	fs, err := testMailbox(srv).Folders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, f := range fs {
		ids = append(ids, f.ID)
	}
	// Ni racine, ni contacts, ni point de montage, ni recherche.
	if !slices.Equal(ids, []string{"2", "257", "3", "260"}) {
		t.Fatalf("dossiers = %v", ids)
	}
	inbox := fs[0]
	if inbox.Name != "Inbox" || inbox.ParentID != "1" || inbox.Count != 42 || inbox.Unread != 3 || inbox.ModSeq != 5100 {
		t.Fatalf("Inbox = %+v", inbox)
	}
	if fs[1].ParentID != "2" || fs[1].ModSeq != 4800 || fs[1].Color != 5 || fs[1].RGB != "" {
		t.Fatalf("Projets = %+v", fs[1])
	}
	if fs[0].Color != 0 || fs[0].RGB != "" || fs[3].RGB != "#3366CC" {
		t.Fatalf("couleurs : Inbox = %+v, Recherche = %+v", fs[0], fs[3])
	}
	if ms.last["view"] != "message" {
		t.Fatalf("requête = %v", ms.last)
	}
}

func TestSearch(t *testing.T) {
	ms, srv := newMailServer(t)
	ms.soap["SearchRequest"] = "search_modseq.json"

	page, err := testMailbox(srv).Search(context.Background(), ModifiedSinceQuery("2", 4900), 0, 5000)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"query": `inid:"2" modseq:>4900`, "resultMode": "MODSEQ",
		"sortBy": "dateDesc", "types": "message", "limit": float64(MaxPageSize),
		"fetch": "all", "max": float64(1)}
	for k, v := range want {
		if ms.last[k] != v {
			t.Errorf("requête[%s] = %v, attendu %v", k, ms.last[k], v)
		}
	}
	if !page.More || len(page.Messages) != 2 {
		t.Fatalf("page = %+v", page)
	}
	m := page.Messages[0]
	if m.ID != "512" || m.FolderID != "2" || m.Flags != "ua" || m.ModSeq != 5100 || m.Rev != 5090 ||
		m.Subject != "Réunion de lundi" || !m.Date.Equal(time.UnixMilli(1765000000000)) {
		t.Fatalf("message = %+v", m)
	}
	if h, _ := ms.last["header"].([]any); len(h) != 2 {
		t.Errorf("en-têtes demandés = %v", ms.last["header"])
	}
	if m.From != (Address{Name: "Alice Martin", Email: "alice@example.test"}) ||
		len(m.To) != 1 || m.To[0].Email != "carol@example.test" || len(m.Cc) != 0 {
		t.Fatalf("adresses = %+v / %+v / %+v", m.From, m.To, m.Cc)
	}
	// Destinataires absents de e : lus dans l'en-tête brut, mots encodés compris.
	want2 := []Address{{Name: "Zélie Martin", Email: "zelie@example.test"}, {Email: "dan@example.test"}}
	if m := page.Messages[1]; !slices.Equal(m.To, want2) {
		t.Fatalf("À (en-tête) = %+v", m.To)
	}
}

func TestParseAddressList(t *testing.T) {
	got := ParseAddressList([]string{"Bob <bob@example.test>", "pas une adresse <",
		"=?ISO-8859-1?Q?Andr=E9?= <andre@example.test>, =?KOI8-R?Q?x?= <ivan@example.test>"})
	want := []Address{{Name: "Bob", Email: "bob@example.test"}, {Name: "André", Email: "andre@example.test"},
		{Name: "x", Email: "ivan@example.test"}}
	if !slices.Equal(got, want) {
		t.Fatalf("%+v", got)
	}
	if ParseAddressList(nil) != nil {
		t.Fatal("aucun en-tête : adresses")
	}
}

func TestSearchIDs(t *testing.T) {
	ms, srv := newMailServer(t)
	ms.soap["SearchRequest"] = "search_ids.json"

	ids, more, err := testMailbox(srv).SearchIDs(context.Background(), InFolderQuery("2"), 1000, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if more || !slices.Equal(ids, []string{"512", "498"}) {
		t.Fatalf("ids = %v, more = %v", ids, more)
	}
	if ms.last["resultMode"] != "IDS" || ms.last["offset"] != float64(1000) {
		t.Fatalf("requête = %v", ms.last)
	}
}

func TestContent(t *testing.T) {
	ms, srv := newMailServer(t)
	mb := testMailbox(srv)
	ctx := context.Background()

	r, err := mb.Content(ctx, "512")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(r)
	r.Close()
	if !strings.Contains(string(body), "Subject: test") {
		t.Fatalf("contenu = %q", body)
	}
	if ms.cookie != "tok123" || !strings.Contains(ms.restURL, "id=512") {
		t.Fatalf("cookie = %q, url = %q", ms.cookie, ms.restURL)
	}

	if _, err := mb.Content(ctx, "999"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("message absent : %v", err)
	}
	if _, err := mb.Content(ctx, "401"); !errors.Is(err, ErrAuthExpired) {
		t.Fatalf("token refusé : %v", err)
	}
}

func TestAuthExpired(t *testing.T) {
	ms, srv := newMailServer(t)
	ms.soap["GetFolderRequest"] = "fault_auth_expired.json"
	ms.status = 500

	if _, err := testMailbox(srv).Folders(context.Background()); !errors.Is(err, ErrAuthExpired) {
		t.Fatalf("err = %v", err)
	}
}

func TestMsgAction(t *testing.T) {
	ms, srv := newMailServer(t)
	mb := testMailbox(srv)
	ctx := context.Background()

	ms.soap["MsgActionRequest"] = "msgaction.json"
	if err := mb.MsgAction(ctx, "move", []string{"512"}, "257"); err != nil {
		t.Fatal(err)
	}
	action, _ := ms.last["action"].(map[string]any)
	if action["op"] != "move" || action["id"] != "512" || action["l"] != "257" {
		t.Fatalf("requête = %v", ms.last)
	}
	if err := mb.MsgAction(ctx, "!read", []string{"512", "513"}, ""); err != nil {
		t.Fatal(err)
	}
	action, _ = ms.last["action"].(map[string]any)
	if action["op"] != "!read" || action["id"] != "512,513" || action["l"] != nil {
		t.Fatalf("requête = %v", ms.last)
	}
	if err := mb.MsgAction(ctx, "spam", []string{"512"}, ""); err == nil {
		t.Fatal("opération inconnue acceptée")
	}

	ms.soap["MsgActionRequest"] = "msgaction_nei.json"
	if err := mb.MsgAction(ctx, "read", []string{"999"}, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("message absent : %v", err)
	}

	ms.soap["MsgActionRequest"] = "fault_no_such_folder.json"
	ms.status = 500
	err := mb.MsgAction(ctx, "move", []string{"512"}, "999")
	if !errors.Is(err, ErrServer) || FaultCode(err) != "mail.NO_SUCH_FOLDER" {
		t.Fatalf("dossier absent : %v", err)
	}
}

// Trace (mode debug du compte) : échanges SOAP écrits, token masqué ; rien
// sans trace.
func TestTrace(t *testing.T) {
	ms, srv := newMailServer(t)
	ms.soap["GetFolderRequest"] = "getfolder.json"
	var buf strings.Builder
	trace := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	c := &Client{HTTP: srv.Client()}
	if _, err := c.Mailbox(srv.URL+"/service/soap", Token{Raw: "tok123"}, trace).Folders(context.Background()); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "GetFolderRequest") || !strings.Contains(out, "soap response") || strings.Contains(out, "tok123") {
		t.Fatalf("trace = %s", out)
	}
}

func TestSetFolderColor(t *testing.T) {
	ms, srv := newMailServer(t)
	mb := testMailbox(srv)
	ctx := context.Background()
	ms.soap["FolderActionRequest"] = "folderaction.json"

	for _, tc := range []struct {
		color string
		want  map[string]any
	}{
		{"5", map[string]any{"op": "color", "id": "257", "color": float64(5), "rgb": nil}},
		{"", map[string]any{"op": "color", "id": "257", "color": float64(0), "rgb": nil}},
		{"#3366CC", map[string]any{"op": "color", "id": "257", "color": nil, "rgb": "#3366CC"}},
	} {
		if err := mb.SetFolderColor(ctx, "257", tc.color); err != nil {
			t.Fatalf("%q : %v", tc.color, err)
		}
		action, _ := ms.last["action"].(map[string]any)
		for k, v := range tc.want {
			if action[k] != v {
				t.Errorf("%q : action[%s] = %v, attendu %v", tc.color, k, action[k], v)
			}
		}
	}
	if err := mb.SetFolderColor(ctx, "257", "12"); err == nil {
		t.Fatal("couleur incorrecte acceptée")
	}
}

func TestCreateFolder(t *testing.T) {
	ms, srv := newMailServer(t)
	mb := testMailbox(srv)
	ctx := context.Background()

	ms.soap["CreateFolderRequest"] = "createfolder.json"
	f, err := mb.CreateFolder(ctx, "2", "Factures 2026")
	if err != nil {
		t.Fatal(err)
	}
	if f.ID != "312" || f.ParentID != "2" || f.Name != "Factures 2026" {
		t.Fatalf("dossier = %+v", f)
	}
	req, _ := ms.last["folder"].(map[string]any)
	if req["name"] != "Factures 2026" || req["l"] != "2" || req["view"] != "message" {
		t.Fatalf("requête = %v", ms.last)
	}

	ms.soap["CreateFolderRequest"] = "fault_already_exists.json"
	ms.status = 500
	if _, err := mb.CreateFolder(ctx, "2", "Factures 2026"); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("doublon : %v", err)
	}
}

func TestTags(t *testing.T) {
	ms, srv := newMailServer(t)
	ms.soap["GetTagRequest"] = "gettag.json"
	tags, err := testMailbox(srv).Tags(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []Tag{
		{ID: "64", Name: "Important", Color: 5, Unread: 2, Count: 7},
		{ID: "65", Name: "Perso", RGB: "#3366CC", Count: 1},
	}
	if !slices.Equal(tags, want) {
		t.Fatalf("tags = %+v", tags)
	}
}

func TestCreateTag(t *testing.T) {
	ms, srv := newMailServer(t)
	mb := testMailbox(srv)
	ctx := context.Background()

	ms.soap["CreateTagRequest"] = "createtag.json"
	tag, err := mb.CreateTag(ctx, "Factures", "#3366CC")
	if err != nil {
		t.Fatal(err)
	}
	if tag.ID != "66" || tag.Name != "Factures" || tag.RGB != "#3366CC" {
		t.Fatalf("tag = %+v", tag)
	}
	req, _ := ms.last["tag"].(map[string]any)
	if req["name"] != "Factures" || req["rgb"] != "#3366CC" || req["color"] != nil {
		t.Fatalf("requête = %v", ms.last)
	}

	if _, err := mb.CreateTag(ctx, "Factures", "4"); err != nil {
		t.Fatal(err)
	}
	if req, _ := ms.last["tag"].(map[string]any); req["color"] != float64(4) || req["rgb"] != nil {
		t.Fatalf("requête = %v", ms.last)
	}
	if _, err := mb.CreateTag(ctx, "Factures", "12"); err == nil {
		t.Fatal("couleur incorrecte acceptée")
	}

	ms.soap["CreateTagRequest"] = "fault_already_exists.json"
	ms.status = 500
	if _, err := mb.CreateTag(ctx, "Factures", ""); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("doublon : %v", err)
	}
}

func TestTagActions(t *testing.T) {
	ms, srv := newMailServer(t)
	mb := testMailbox(srv)
	ctx := context.Background()
	ms.soap["TagActionRequest"] = "tagaction.json"

	for _, tc := range []struct {
		do   func() error
		want map[string]any
	}{
		{func() error { return mb.RenameTag(ctx, "64", "Urgent") },
			map[string]any{"op": "rename", "id": "64", "name": "Urgent"}},
		{func() error { return mb.SetTagColor(ctx, "64", "5") },
			map[string]any{"op": "color", "id": "64", "color": float64(5), "rgb": nil}},
		{func() error { return mb.SetTagColor(ctx, "64", "#3366CC") },
			map[string]any{"op": "color", "id": "64", "color": nil, "rgb": "#3366CC"}},
		{func() error { return mb.SetTagColor(ctx, "64", "") },
			map[string]any{"op": "color", "id": "64", "color": float64(0)}},
		{func() error { return mb.DeleteTag(ctx, "64") },
			map[string]any{"op": "delete", "id": "64", "name": nil}},
	} {
		if err := tc.do(); err != nil {
			t.Fatal(err)
		}
		action, _ := ms.last["action"].(map[string]any)
		for k, v := range tc.want {
			if action[k] != v {
				t.Errorf("action[%s] = %v, attendu %v (%v)", k, action[k], v, action)
			}
		}
	}
	if err := mb.SetTagColor(ctx, "64", "12"); err == nil {
		t.Fatal("couleur incorrecte acceptée")
	}

	ms.soap["TagActionRequest"] = "fault_no_such_tag.json"
	ms.status = 500
	if err := mb.DeleteTag(ctx, "99"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("tag absent : %v", err)
	}
}

func TestSendMessage(t *testing.T) {
	ms, srv := newMailServer(t)
	mb := testMailbox(srv)
	ctx := context.Background()
	ms.soap["SendMsgRequest"] = "sendmsg.json"

	file := func(name, content string) OutFile {
		return OutFile{Name: name, ContentType: "text/plain", Size: int64(len(content)),
			Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(content)), nil }}
	}
	err := mb.SendMessage(ctx, OutMessage{
		To:      []Address{{Name: "Alice", Email: "alice@example.test"}},
		Cc:      []Address{{Email: "bob@example.test"}},
		Bcc:     []Address{{Email: "carol@example.test"}},
		Subject: "Re: bonjour", Text: "texte",
		OrigID: "512", ReplyType: ReplyTypeReply, SendUID: "u-1",
		Files: []OutFile{file("a.txt", "contenu a"), file("b.txt", "bb")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ms.uploads) != 2 || ms.uploads[0].body != "contenu a" || ms.uploads[0].length != 9 ||
		!strings.Contains(ms.uploads[0].contentType, `name=a.txt`) {
		t.Fatalf("uploads = %+v", ms.uploads)
	}
	m, _ := ms.last["m"].(map[string]any)
	if m["origid"] != "512" || m["rt"] != "r" {
		t.Fatalf("message = %v", m)
	}
	if ms.last["suid"] != "u-1" {
		t.Fatalf("suid = %v", ms.last["suid"])
	}
	if att, _ := m["attach"].(map[string]any); att["aid"] != "aid-1,aid-2" {
		t.Fatalf("pièces jointes = %v", m["attach"])
	}
	emails, _ := m["e"].([]any)
	var got []string
	for _, e := range emails {
		e := e.(map[string]any)
		got = append(got, e["t"].(string)+":"+e["a"].(string))
	}
	if want := []string{"t:alice@example.test", "c:bob@example.test", "b:carol@example.test"}; !slices.Equal(got, want) {
		t.Fatalf("adresses = %v", got)
	}

	ms.tooBig = true
	err = mb.SendMessage(ctx, OutMessage{To: []Address{{Email: "alice@example.test"}}, Files: []OutFile{file("a", "x")}})
	if FaultCode(err) != FaultTooLarge {
		t.Fatalf("trop gros : %v", err)
	}

	ms.soap["SendMsgRequest"] = "fault_send_address.json"
	ms.status = 500
	err = mb.SendMessage(ctx, OutMessage{To: []Address{{Email: "nobody@example.test"}}})
	if !errors.Is(err, ErrServer) || FaultCode(err) != "mail.SEND_ABORTED_ADDRESS_FAILURE" {
		t.Fatalf("adresse refusée : %v", err)
	}
}
