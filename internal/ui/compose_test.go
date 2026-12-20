package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/test"

	"github.com/RaoH37/rdesktop/internal/account"
	"github.com/RaoH37/rdesktop/internal/carbonio"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// okAuth accepte tout mot de passe (comptes de test).
type okAuth struct{}

func (okAuth) Login(context.Context, string, string, string) (carbonio.Token, error) {
	return carbonio.Token{Raw: "t", ExpiresAt: time.Now().Add(time.Hour)}, nil
}

// testSession ouvre un compte fictif, sans synchronisation.
func testSession(t *testing.T) (*controller, *account.Session) {
	t.Helper()
	svc, err := account.Open(t.TempDir(), okAuth{})
	if err != nil {
		t.Fatal(err)
	}
	svc.KDFIterations = 1000
	t.Cleanup(func() { svc.Close() })
	sess, err := svc.Create(context.Background(), account.NewAccount{
		Email: "alice@example.test", Password: "pw", Server: "mail.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	c := &controller{svc: svc, sess: sess, app: fyne.CurrentApp(), win: test.NewWindow(nil)}
	return c, sess
}

func TestComposerSend(t *testing.T) {
	test.NewTempApp(t)
	c, sess := testSession(t)
	ctx := context.Background()

	k := c.openComposer(sess, account.Compose{
		To:      []appsync.Address{{Name: "Bob", Email: "bob@example.test"}},
		Subject: "Re: Projet", Text: "\n\n> citation\n", OrigID: "100", ReplyType: carbonio.ReplyTypeReply,
	}, "")
	if k.to.Text != "Bob <bob@example.test>" || k.subject.Text != "Re: Projet" || k.win.Title() != "Re: Projet" {
		t.Fatalf("champs : %q, %q, %q", k.to.Text, k.subject.Text, k.win.Title())
	}
	if k.win.Canvas().Focused() != k.body {
		t.Fatal("réponse : le focus doit être dans le texte")
	}

	// Adresse illisible : rien n'est envoyé, la fenêtre reste.
	k.cc.SetText("pas une adresse")
	k.trySend()
	if k.win.Canvas().Overlays().Top() == nil {
		t.Fatal("erreur d'adresse non affichée")
	}
	k.win.Canvas().Overlays().Remove(k.win.Canvas().Overlays().Top())
	k.cc.SetText("")

	path := filepath.Join(t.TempDir(), "plan.txt")
	os.WriteFile(path, []byte("plan"), 0o600)
	k.addFile(storage.NewFileURI(path))
	k.addFile(storage.NewFileURI(path)) // pas deux fois
	if len(k.files) != 1 || !k.attach.Visible() {
		t.Fatalf("pièces jointes : %v", k.files)
	}

	// Ctrl+Entrée dans le texte envoie. Le test attend la fin de l'envoi sans
	// toucher à l'interface (le pilote de test exécute fyne.Do dans la
	// goroutine de l'envoi).
	sent := make(chan struct{})
	k.afterTry = func() { close(sent) }
	k.body.TypedShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyReturn, Modifier: fyne.KeyModifierShortcutDefault})
	select {
	case <-sent:
	case <-time.After(5 * time.Second):
		t.Fatal("envoi trop long")
	}
	if !k.done || len(c.composers) != 0 {
		t.Fatal("fenêtre pas fermée après l'envoi")
	}
	out, err := sess.Outbox(ctx)
	if err != nil || len(out) != 1 {
		t.Fatalf("boîte d'envoi : %+v, %v", out, err)
	}
	d := out[0].Draft
	if d.Subject != "Re: Projet" || d.OrigID != "100" || len(d.To) != 1 || d.To[0].Email != "bob@example.test" ||
		len(d.Files) != 1 || d.Files[0].Name != "plan.txt" {
		t.Fatalf("message : %+v", d)
	}
}

func TestComposerClose(t *testing.T) {
	test.NewTempApp(t)
	c, sess := testSession(t)

	// Sans changement : se ferme sans question.
	k := c.openComposer(sess, account.Compose{}, "")
	if k.win.Title() != "Nouveau message" {
		t.Fatalf("titre : %q", k.win.Title())
	}
	k.askClose()
	if !k.done || len(c.composers) != 0 {
		t.Fatal("fenêtre vide non fermée")
	}

	// Avec du texte : confirmation.
	k = c.openComposer(sess, account.Compose{}, "")
	k.body.SetText("brouillon")
	k.askClose()
	if k.done || k.win.Canvas().Overlays().Top() == nil {
		t.Fatal("confirmation attendue")
	}

	// La session se ferme : les fenêtres aussi, sans question.
	c.closeSession()
	if !k.done || len(c.composers) != 0 {
		t.Fatal("fenêtre restée ouverte")
	}
}

func TestOutboxText(t *testing.T) {
	for _, tc := range []struct {
		pending, failed int
		want            string
	}{
		{0, 0, ""},
		{1, 0, "1 message en attente d'envoi"},
		{3, 0, "3 messages en attente d'envoi"},
		{0, 1, "1 non envoyé"},
		{2, 2, "2 messages en attente d'envoi, 2 non envoyés"},
	} {
		if got := outboxText(tc.pending, tc.failed); got != tc.want {
			t.Errorf("%d, %d : %q", tc.pending, tc.failed, got)
		}
	}
}
