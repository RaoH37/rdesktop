package account

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/store"
)

// fakeAuth simule le serveur : un mot de passe valide par email, ou hors ligne.
type fakeAuth struct {
	mu        sync.Mutex
	passwords map[string]string
	offline   bool
	calls     int
}

func (f *fakeAuth) Login(_ context.Context, _, email, password string) (carbonio.Token, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.offline {
		return carbonio.Token{}, carbonio.ErrUnreachable
	}
	if f.passwords[email] != password {
		return carbonio.Token{}, carbonio.ErrBadCredentials
	}
	return carbonio.Token{Raw: "tok-" + email, ExpiresAt: time.Now().Add(time.Hour)}, nil
}

func newService(t *testing.T) (*Service, *fakeAuth) {
	t.Helper()
	auth := &fakeAuth{passwords: map[string]string{"alice@example.test": "pw1"}}
	s, err := Open(t.TempDir(), auth)
	if err != nil {
		t.Fatal(err)
	}
	s.KDFIterations = 1000
	t.Cleanup(func() { s.Close() })
	return s, auth
}

var alice = NewAccount{
	Email: "alice@example.test", Password: "pw1",
	Server: "mail.example.test",
}

func create(t *testing.T, s *Service, in NewAccount) *Session {
	t.Helper()
	sess, err := s.Create(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	return sess
}

func TestDefaultServer(t *testing.T) {
	if got := DefaultServer(" alice@example.test "); got != "example.test" {
		t.Fatalf("DefaultServer = %q", got)
	}
	if got := DefaultServer("pas-un-email"); got != "" {
		t.Fatalf("DefaultServer = %q", got)
	}
}

func TestSOAPURLForServer(t *testing.T) {
	const want = "https://mail.example.test/service/soap"
	for _, in := range []string{
		"mail.example.test", " Mail.Example.Test ", "mail.example.test/",
		"https://mail.example.test", "http://mail.example.test",
		"https://mail.example.test/service/soap", "https://mail.example.test/carbonio/",
	} {
		if got, err := SOAPURLForServer(in); err != nil || got != want {
			t.Errorf("%q : %q %v, attendu %q", in, got, err, want)
		}
	}
	if got, _ := SOAPURLForServer("mail.example.test:8443"); got != "https://mail.example.test:8443/service/soap" {
		t.Errorf("port : %q", got)
	}
	for _, in := range []string{"", "   ", "ftp://mail.example.test", "https://", "alice@mail.example.test", "mail example.test", ":8443"} {
		if got, err := SOAPURLForServer(in); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%q accepté : %q", in, got)
		}
	}
}

func TestCreateValidation(t *testing.T) {
	s, auth := newService(t)
	ctx := context.Background()
	for name, in := range map[string]NewAccount{
		"email":        {Email: "alice", Password: "x", Server: alice.Server},
		"email + nom":  {Email: "Alice <alice@example.test>", Password: "x", Server: alice.Server},
		"mot de passe": {Email: alice.Email, Server: alice.Server},
		"url":          {Email: alice.Email, Password: "x", Server: "ftp://x"},
	} {
		if _, err := s.Create(ctx, in); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s : err = %v", name, err)
		}
	}
	if auth.calls != 0 {
		t.Fatal("aucun appel serveur attendu pour une saisie invalide")
	}
}

func TestCreateFailureLeavesNothing(t *testing.T) {
	s, _ := newService(t)
	in := alice
	in.Password = "faux"
	if _, err := s.Create(context.Background(), in); !errors.Is(err, carbonio.ErrBadCredentials) {
		t.Fatalf("err = %v", err)
	}
	if list, _ := s.List(context.Background()); len(list) != 0 {
		t.Fatal("aucun compte ne doit être enregistré")
	}
	if _, err := os.Stat(filepath.Join(s.Root(), "accounts")); !os.IsNotExist(err) {
		t.Fatal("aucun dossier de compte ne doit rester")
	}
}

func TestCreateAndUnlock(t *testing.T) {
	s, auth := newService(t)
	ctx := context.Background()
	mailRoot := t.TempDir()

	in := alice
	in.MailRoot = mailRoot
	in.BodyDays = 15
	sess := create(t, s, in)
	if !sess.Online() || sess.Token().Raw != "tok-alice@example.test" {
		t.Fatal("la session créée doit être en ligne")
	}
	if want := filepath.Join(mailRoot, sess.Account.ID); sess.Account.MailDir != want {
		t.Fatalf("MailDir = %q, attendu %q", sess.Account.MailDir, want)
	}
	if v, _, _ := sess.Mailbox.GetPref(ctx, PrefBodyDays); v != strconv.Itoa(15) {
		t.Fatalf("body_days = %q", v)
	}
	id := sess.Account.ID
	sess.Close()

	if _, err := s.Create(ctx, alice); !errors.Is(err, ErrAlreadyExists) {
		t.Fatalf("doublon : err = %v", err)
	}

	// Déverrouillage hors ligne.
	auth.offline = true
	if _, err := s.Unlock(ctx, id, "faux"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("Unlock(faux) err = %v", err)
	}
	sess2, err := s.Unlock(ctx, id, "pw1")
	if err != nil {
		t.Fatal(err)
	}
	defer sess2.Close()
	if v, _, _ := sess2.Mailbox.GetPref(ctx, PrefBodyDays); v != "15" {
		t.Fatalf("base relue après déverrouillage : body_days = %q", v)
	}
	if err := sess2.Connect(ctx); !errors.Is(err, carbonio.ErrUnreachable) || sess2.Online() {
		t.Fatalf("Connect hors ligne : err = %v, online = %v", err, sess2.Online())
	}
	auth.offline = false
	if err := sess2.Connect(ctx); err != nil || !sess2.Online() {
		t.Fatalf("Connect : err = %v", err)
	}
}

// Mot de passe changé sur le serveur, compte ouvert avec l'ancien.
func TestPasswordChangedWhileOpen(t *testing.T) {
	s, auth := newService(t)
	ctx := context.Background()
	id := create(t, s, alice).Account.ID

	auth.passwords[alice.Email] = "pw2"
	sess, err := s.Unlock(ctx, id, "pw1")
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if err := sess.Connect(ctx); !errors.Is(err, ErrPasswordChanged) {
		t.Fatalf("Connect : err = %v, attendu ErrPasswordChanged", err)
	}
	if err := sess.UpdatePassword(ctx, "mauvais"); !errors.Is(err, carbonio.ErrBadCredentials) {
		t.Fatalf("UpdatePassword(mauvais) : err = %v", err)
	}
	if err := sess.UpdatePassword(ctx, "pw2"); err != nil || !sess.Online() {
		t.Fatalf("UpdatePassword : err = %v", err)
	}
	if _, err := s.Unlock(ctx, id, "pw2"); err != nil {
		t.Fatalf("le nouveau mot de passe doit ouvrir le compte : %v", err)
	}
}

// Mot de passe changé sur le serveur, l'utilisateur tape le nouveau au lancement.
func TestRekey(t *testing.T) {
	s, auth := newService(t)
	ctx := context.Background()
	id := create(t, s, alice).Account.ID
	auth.passwords[alice.Email] = "pw2"

	if _, err := s.Unlock(ctx, id, "pw2"); !errors.Is(err, ErrWrongPassword) {
		t.Fatal("le nouveau mot de passe ne doit pas encore ouvrir le compte local")
	}
	if _, err := s.Rekey(ctx, id, "pw1", "faux"); !errors.Is(err, carbonio.ErrBadCredentials) {
		t.Fatalf("Rekey avec nouveau mot de passe faux : err = %v", err)
	}
	if _, err := s.Rekey(ctx, id, "oublié", "pw2"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("Rekey avec ancien mot de passe faux : err = %v", err)
	}
	sess, err := s.Rekey(ctx, id, "pw1", "pw2")
	if err != nil {
		t.Fatal(err)
	}
	sess.Close()
	if _, err := s.Unlock(ctx, id, "pw1"); !errors.Is(err, ErrWrongPassword) {
		t.Fatal("l'ancien mot de passe ne doit plus fonctionner")
	}
}

func TestDelete(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	in := alice
	in.MailRoot = t.TempDir()
	sess := create(t, s, in)
	id, mailDir := sess.Account.ID, sess.Account.MailDir
	sess.Close()

	if err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{mailDir, filepath.Join(s.Root(), "accounts", id)} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%s doit être supprimé", dir)
		}
	}
	if _, err := os.Stat(in.MailRoot); err != nil {
		t.Error("le dossier choisi par l'utilisateur doit être conservé")
	}
	if list, _ := s.List(ctx); len(list) != 0 {
		t.Fatal("compte non supprimé")
	}
}

func TestSyncIntervalPref(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	sess := create(t, s, alice)
	if d := sess.SyncInterval(); d != DefaultSyncInterval {
		t.Fatalf("par défaut = %v", d)
	}
	for _, bad := range []time.Duration{0, 20 * time.Second, 25 * time.Hour} {
		if err := sess.SetSyncInterval(ctx, bad); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("%v : err = %v", bad, err)
		}
	}
	if err := sess.SetSyncInterval(ctx, 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	id := sess.Account.ID
	sess.Close()

	sess, err := s.Unlock(ctx, id, alice.Password)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if d := sess.SyncInterval(); d != 15*time.Minute {
		t.Fatalf("après réouverture = %v", d)
	}
}

func TestAppPref(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	if v, err := s.AppPref(ctx, "ui_theme"); v != "" || err != nil {
		t.Fatalf("absente : %q %v", v, err)
	}
	if err := s.SetAppPref(ctx, "ui_theme", "light"); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.AppPref(ctx, "ui_theme"); v != "light" {
		t.Fatalf("lue : %q", v)
	}
}

// Base de compte en clair (format d'avant le chiffrement du fichier entier) :
// supprimée et recréée, chiffrée, au déverrouillage.
func TestPlaintextMailboxRecreated(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	sess := create(t, s, alice)
	id := sess.Account.ID
	sess.Close()

	path := filepath.Join(s.Root(), "accounts", id, "account.db")
	if err := store.RemoveDB(path); err != nil {
		t.Fatal(err)
	}
	old, err := store.OpenApp(path) // une base SQLite en clair quelconque
	if err != nil {
		t.Fatal(err)
	}
	old.Close()

	sess2, err := s.Unlock(ctx, id, "pw1")
	if err != nil {
		t.Fatal(err)
	}
	defer sess2.Close()
	if store.IsPlaintextDB(path) {
		t.Fatal("base toujours en clair")
	}
	if _, err := sess2.Folders(ctx); err != nil {
		t.Fatalf("nouvelle base : %v", err)
	}
}

func TestDirectDeletePref(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	sess := create(t, s, alice)
	if sess.DirectDelete() {
		t.Fatal("par défaut : corbeille attendue")
	}
	if err := sess.SetDirectDelete(ctx, true); err != nil {
		t.Fatal(err)
	}
	id := sess.Account.ID
	sess.Close()

	sess, err := s.Unlock(ctx, id, alice.Password)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if !sess.DirectDelete() {
		t.Fatal("après réouverture : suppression directe attendue")
	}
	if err := sess.SetDirectDelete(ctx, false); err != nil || sess.DirectDelete() {
		t.Fatalf("retour à la corbeille : %v", err)
	}
}

func TestClickableLinksPref(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	sess := create(t, s, alice)
	if sess.ClickableLinks() {
		t.Fatal("par défaut : liens non cliquables attendus")
	}
	if err := sess.SetClickableLinks(ctx, true); err != nil {
		t.Fatal(err)
	}
	id := sess.Account.ID
	sess.Close()

	sess, err := s.Unlock(ctx, id, alice.Password)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if !sess.ClickableLinks() {
		t.Fatal("après réouverture : liens cliquables attendus")
	}
	if err := sess.SetClickableLinks(ctx, false); err != nil || sess.ClickableLinks() {
		t.Fatalf("désactivation : %v", err)
	}
}

func TestDomainColorPref(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	sess := create(t, s, alice)
	if sess.DomainColor() != DefaultDomainColor || sess.Domain() != "example.test" {
		t.Fatalf("par défaut : %q, domaine %q", sess.DomainColor(), sess.Domain())
	}
	for _, bad := range []string{"0", "10", "#12345", "#zzzzzz", "rouge", "01"} {
		if err := sess.SetDomainColor(ctx, bad); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("%q : %v", bad, err)
		}
	}
	if err := sess.SetDomainColor(ctx, "#00aa00"); err != nil {
		t.Fatal(err)
	}
	id := sess.Account.ID
	sess.Close()
	sess, err := s.Unlock(ctx, id, alice.Password)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if sess.DomainColor() != "#00aa00" {
		t.Fatalf("après réouverture : %q", sess.DomainColor())
	}
	if err := sess.SetDomainColor(ctx, ""); err != nil || sess.DomainColor() != "" {
		t.Fatalf("aucune : %q, %v", sess.DomainColor(), err)
	}
	if EmailDomain("Bob@Sub.Example.TEST") != "sub.example.test" || EmailDomain("bob") != "" {
		t.Fatal("EmailDomain")
	}
}
