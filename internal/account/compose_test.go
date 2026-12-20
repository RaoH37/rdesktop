package account

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/message"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

func TestParseAddresses(t *testing.T) {
	got, err := ParseAddresses(` Alice <alice@example.test>, "Dupont, Bob" <bob@example.test>; carol@example.test,`)
	if err != nil {
		t.Fatal(err)
	}
	want := []appsync.Address{
		{Name: "Alice", Email: "alice@example.test"},
		{Name: "Dupont, Bob", Email: "bob@example.test"},
		{Email: "carol@example.test"},
	}
	if len(got) != len(want) {
		t.Fatalf("adresses = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("adresse %d = %+v", i, got[i])
		}
	}
	// Aller-retour par le champ de saisie.
	again, err := ParseAddresses(FormatAddresses(got))
	if err != nil || len(again) != 3 || again[1] != want[1] {
		t.Fatalf("aller-retour = %+v, %v", again, err)
	}
	if got, err := ParseAddresses("  "); err != nil || got != nil {
		t.Fatalf("vide = %+v, %v", got, err)
	}
	if _, err := ParseAddresses("alice@example.test, pas une adresse"); !errors.Is(err, ErrBadAddress) ||
		!strings.Contains(err.Error(), "pas une adresse") {
		t.Fatalf("erreur = %v", err)
	}
	if s := FormatAddresses([]appsync.Address{{Name: "Élodie", Email: "elodie@example.test"}}); s != "Élodie <elodie@example.test>" {
		t.Fatalf("format = %q", s)
	}
}

var origMsg = &message.Message{
	Subject: "Projet",
	From:    []message.Address{{Name: "Bob", Email: "bob@example.test"}},
	To:      []message.Address{{Email: "alice@example.test"}, {Name: "Carol", Email: "carol@example.test"}},
	Cc:      []message.Address{{Email: "dave@example.test"}, {Email: "BOB@example.test"}},
	Date:    time.Date(2026, 12, 20, 10, 23, 0, 0, time.Local),
	Text:    "Bonjour,\n\nà demain\n",
	Attachments: []message.Attachment{
		{Part: "2", Filename: "plan.pdf", ContentType: "application/pdf", Size: 10},
		{Part: "3", Filename: "logo.png", ContentType: "image/png", Inline: true},
	},
}

func emails(list []appsync.Address) string {
	var out []string
	for _, a := range list {
		out = append(out, a.Email)
	}
	return strings.Join(out, ",")
}

func TestReplyCompose(t *testing.T) {
	c := ReplyCompose(origMsg, "100", false, "Alice@example.test")
	if emails(c.To) != "bob@example.test" || len(c.Cc) != 0 || c.Subject != "Re: Projet" ||
		c.OrigID != "100" || c.ReplyType != carbonio.ReplyTypeReply {
		t.Fatalf("réponse = %+v", c)
	}
	want := "\n\nLe 20/12/2026 à 10:23, Bob <bob@example.test> a écrit :\n> Bonjour,\n>\n> à demain\n"
	if c.Text != want {
		t.Fatalf("texte = %q", c.Text)
	}

	all := ReplyCompose(origMsg, "100", true, "alice@example.test")
	if emails(all.To) != "bob@example.test" || emails(all.Cc) != "carol@example.test,dave@example.test" {
		t.Fatalf("réponse à tous = %+v", all)
	}

	// Reply-To prioritaire ; « Re: » pas doublé.
	m := *origMsg
	m.Subject = "RE: Projet"
	m.ReplyTo = []message.Address{{Email: "liste@example.test"}}
	if c := ReplyCompose(&m, "100", false, "alice@example.test"); emails(c.To) != "liste@example.test" || c.Subject != "RE: Projet" {
		t.Fatalf("réponse = %+v", c)
	}

	// Réponse à son propre message : aux destinataires d'origine.
	m = *origMsg
	m.From = []message.Address{{Email: "alice@example.test"}}
	if c := ReplyCompose(&m, "100", false, "alice@example.test"); emails(c.To) != "carol@example.test" {
		t.Fatalf("réponse à soi = %+v", c)
	}
}

func TestForwardCompose(t *testing.T) {
	c := ForwardCompose(origMsg, "100")
	if len(c.To) != 0 || c.Subject != "Fwd: Projet" || c.ReplyType != carbonio.ReplyTypeForward {
		t.Fatalf("transfert = %+v", c)
	}
	for _, s := range []string{"-------- Message transféré --------", "Objet : Projet", "De : Bob <bob@example.test>",
		"À : alice@example.test, Carol <carol@example.test>", "Cc : dave@example.test", "à demain"} {
		if !strings.Contains(c.Text, s) {
			t.Fatalf("texte sans %q : %q", s, c.Text)
		}
	}
	if len(c.Forward) != 1 || c.Forward[0].Part != "2" || c.Forward[0].Name != "plan.pdf" || c.Forward[0].MessageID != "100" {
		t.Fatalf("pièces jointes = %+v", c.Forward)
	}
}

func TestSend(t *testing.T) {
	s, _ := newService(t)
	var gen atomic.Int32
	var sent []sentMessage
	sendErr := &atomic.Value{}
	s.Remote = func(string, carbonio.Token, *slog.Logger) appsync.Remote {
		return fakeRemote{server: &gen, sent: &sent, sendErr: sendErr}
	}
	sess := create(t, s, alice)
	ctx := context.Background()
	statuses := make(chan appsync.Status, 10)
	sess.StartSync(func(st appsync.Status) { statuses <- st }, nil, nil)
	waitStatus(t, statuses)

	if err := sess.Send(ctx, Compose{Subject: "x"}); !errors.Is(err, ErrNoRecipient) {
		t.Fatalf("sans destinataire : %v", err)
	}
	path := filepath.Join(t.TempDir(), "mes-notes.txt")
	os.WriteFile(path, []byte("mes notes"), 0o600)
	// Pièce jointe introuvable : rien n'est mis en boîte d'envoi.
	if err := sess.Send(ctx, Compose{To: []appsync.Address{{Email: "bob@example.test"}},
		Files: []string{path + ".absent"}}); err == nil {
		t.Fatal("fichier absent accepté")
	}

	orig, err := sess.OpenMessage(ctx, "100")
	if err != nil {
		t.Fatal(err)
	}
	c := ForwardCompose(orig, "100")
	c.To = []appsync.Address{{Email: "bob@example.test"}}
	c.Files = []string{path}
	if err := sess.Send(ctx, c); err != nil {
		t.Fatal(err)
	}
	// Le fichier d'origine peut disparaître : il a été copié.
	os.Remove(path)
	if st := waitStatus(t, statuses); st.Err != nil || st.Result.Sent != 1 {
		t.Fatalf("état = %+v", st)
	}
	if len(sent) != 1 || sent[0].files["mes-notes.txt"] != "mes notes" || sent[0].files[orig.Attachments[0].Filename] != "notes" ||
		sent[0].msg.Subject != "Fwd: Bonjour" || sent[0].msg.ReplyType != "w" {
		t.Fatalf("envoyés = %+v", sent)
	}
	if out, err := sess.Outbox(ctx); err != nil || len(out) != 0 {
		t.Fatalf("boîte d'envoi = %+v, %v", out, err)
	}

	// Refusé : gardé, puis abandonné.
	sendErr.Store(error(&carbonio.ServerError{Code: "mail.SEND_ABORTED_ADDRESS_FAILURE"}))
	os.WriteFile(path, []byte("v2"), 0o600)
	if err := sess.Send(ctx, Compose{To: []appsync.Address{{Email: "nobody@example.test"}}, Files: []string{path}}); err != nil {
		t.Fatal(err)
	}
	if st := waitStatus(t, statuses); st.Result.Unsent != 1 {
		t.Fatalf("état = %+v", st)
	}
	out, _ := sess.Outbox(ctx)
	if len(out) != 1 || !out[0].Failed {
		t.Fatalf("boîte d'envoi = %+v", out)
	}
	outDir := filepath.Join(sess.Account.MailDir, "outbox")
	if files, _ := os.ReadDir(outDir); len(files) != 1 {
		t.Fatalf("fichiers = %d", len(files))
	}
	if err := sess.DiscardOutgoing(ctx, out[0].Num); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(outDir); len(files) != 0 {
		t.Fatalf("fichiers restants = %d", len(files))
	}
	if out, _ := sess.Outbox(ctx); len(out) != 0 {
		t.Fatalf("boîte d'envoi = %+v", out)
	}
}
