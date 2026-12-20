package account

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"

	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/keystore"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

func TestRemember(t *testing.T) {
	s, auth := newService(t)
	keys := &keystore.Memory{}
	s.Keys = keys
	var gen atomic.Int32
	s.Remote = func(string, carbonio.Token, *slog.Logger) appsync.Remote { return fakeRemote{server: &gen} }
	ctx := context.Background()

	sess := create(t, s, alice)
	id := sess.Account.ID
	if sess.Remembered() {
		t.Fatal("mémorisé par défaut")
	}
	if _, err := s.UnlockRemembered(ctx, id); !errors.Is(err, ErrNotRemembered) {
		t.Fatalf("non mémorisé : %v", err)
	}
	if err := sess.Remember(ctx); err != nil || !sess.Remembered() {
		t.Fatalf("Remember : %v", err)
	}
	if _, err := keys.Get(deviceKeyName(id)); err != nil {
		t.Fatal("clé d'appareil absente du trousseau")
	}
	sess.Close()

	// Ouverture sans mot de passe ni réseau, jeton repris.
	calls := auth.calls
	sess, err := s.UnlockRemembered(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { sess.Close() }()
	if sess.Token().Raw != "tok-alice@example.test" || auth.calls != calls {
		t.Fatalf("jeton %q, connexions %d", sess.Token().Raw, auth.calls-calls)
	}
	if _, err := sess.remote(ctx, false); err != nil || auth.calls != calls {
		t.Fatalf("jeton conservé non utilisé : %v", err)
	}
	// Jeton refusé (renouvellement demandé) : il faut le mot de passe.
	if _, err := sess.remote(ctx, true); !errors.Is(err, ErrNeedPassword) || auth.calls != calls {
		t.Fatalf("sans mot de passe : %v, connexions %d", err, auth.calls-calls)
	}
	if err := sess.UpdatePassword(ctx, "faux"); !errors.Is(err, carbonio.ErrBadCredentials) {
		t.Fatalf("mauvais mot de passe : %v", err)
	}
	if err := sess.UpdatePassword(ctx, "pw1"); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.remote(ctx, true); err != nil {
		t.Fatalf("avec le mot de passe : %v", err)
	}

	// Oublier : mot de passe de nouveau nécessaire, trousseau et jeton effacés.
	if err := sess.Forget(ctx); err != nil || sess.Remembered() {
		t.Fatalf("Forget : %v", err)
	}
	if _, err := keys.Get(deviceKeyName(id)); !errors.Is(err, keystore.ErrNotFound) {
		t.Fatal("clé d'appareil restée dans le trousseau")
	}
	if _, ok, _ := sess.Mailbox.GetSecret(ctx, tokenSecret); ok {
		t.Fatal("jeton resté dans la base")
	}
	sess.Close()
	if _, err := s.UnlockRemembered(ctx, id); !errors.Is(err, ErrNotRemembered) {
		t.Fatalf("après Forget : %v", err)
	}

	// Clé disparue du trousseau : mot de passe demandé.
	sess, err = s.Unlock(ctx, id, "pw1")
	if err != nil {
		t.Fatal(err)
	}
	sess.Remember(ctx)
	sess.Close()
	keys.Delete(deviceKeyName(id))
	if _, err := s.UnlockRemembered(ctx, id); !errors.Is(err, ErrNotRemembered) {
		t.Fatalf("clé disparue : %v", err)
	}
	sess, _ = s.Unlock(ctx, id, "pw1")
}

// Suppression du compte : la clé d'appareil quitte le trousseau.
func TestRememberDelete(t *testing.T) {
	s, _ := newService(t)
	keys := &keystore.Memory{}
	s.Keys = keys
	ctx := context.Background()
	sess := create(t, s, alice)
	id := sess.Account.ID
	if err := sess.Remember(ctx); err != nil {
		t.Fatal(err)
	}
	sess.Close()
	if err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := keys.Get(deviceKeyName(id)); !errors.Is(err, keystore.ErrNotFound) {
		t.Fatal("clé d'appareil restée après suppression du compte")
	}
}

// Sans trousseau : l'option est indisponible.
func TestRememberUnavailable(t *testing.T) {
	s, _ := newService(t)
	sess := create(t, s, alice)
	if s.RememberAvailable() {
		t.Fatal("disponible sans trousseau")
	}
	if err := sess.Remember(context.Background()); !errors.Is(err, keystore.ErrUnavailable) {
		t.Fatalf("Remember : %v", err)
	}
}
