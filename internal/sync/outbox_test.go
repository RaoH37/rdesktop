package sync

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/store"
)

// queue fait une action locale, comme l'UI.
func (f *fixture) queue(t *testing.T, op string, target string, ids ...string) {
	t.Helper()
	if _, err := f.engine.Mailbox.QueueMessageAction(context.Background(), op, ids, target,
		f.engine.now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) local(t *testing.T, id string) store.Message {
	t.Helper()
	m, err := f.engine.Mailbox.GetMessage(context.Background(), id)
	if err != nil {
		t.Fatalf("message %s : %v", id, err)
	}
	return m
}

func TestActionsSent(t *testing.T) {
	f := newFixture(t)
	f.srv.addFolder("3", "1", "Trash")
	f.srv.addFolder("257", "1", "Projets")
	a := f.srv.add("2", time.Hour, "a")
	b := f.srv.add("2", 2*time.Hour, "b")
	c := f.srv.add("2", 3*time.Hour, "c")
	d := f.srv.add("3", 4*time.Hour, "d")
	f.run(t)

	f.queue(t, store.OpRead, "", a, b)
	f.queue(t, store.OpFlag, "", a)
	f.queue(t, store.OpMove, "257", b)
	f.queue(t, store.OpTrash, "", c)
	f.queue(t, store.OpDelete, "", d)
	if m := f.local(t, b); m.FolderID != "257" || m.Flags != "" {
		t.Fatalf("effet local immédiat : %+v", m)
	}

	res := f.run(t)
	want := []string{"read " + a, "read " + b, "flag " + a, "move " + b + " 257", "trash " + c, "delete " + d}
	if !slices.Equal(f.srv.actions, want) {
		t.Fatalf("actions = %q", f.srv.actions)
	}
	if res.Sent != 6 || res.Rejected != 0 || res.Pending != 0 {
		t.Fatalf("résultat = %+v", res)
	}
	f.assertSame(t)

	// Rien de plus à envoyer.
	f.srv.actions = nil
	f.run(t)
	if len(f.srv.actions) != 0 {
		t.Fatalf("actions renvoyées : %q", f.srv.actions)
	}
}

// Hors ligne, l'action reste en attente et l'état local est conservé.
func TestActionsOffline(t *testing.T) {
	f := newFixture(t)
	f.srv.addFolder("257", "1", "Projets")
	a := f.srv.add("2", time.Hour, "a")
	f.run(t)

	f.queue(t, store.OpMove, "257", a)
	f.srv.unreachable = true
	res, err := f.engine.Run(context.Background())
	if !errors.Is(err, carbonio.ErrUnreachable) || res.Pending != 1 {
		t.Fatalf("err = %v, résultat = %+v", err, res)
	}
	if m := f.local(t, a); m.FolderID != "257" {
		t.Fatalf("action locale perdue : %+v", m)
	}

	f.srv.unreachable = false
	if res := f.run(t); res.Sent != 1 || res.Pending != 0 {
		t.Fatalf("résultat = %+v", res)
	}
	f.assertSame(t)
}

// Refus définitif : l'action est annulée localement dans la même passe.
func TestActionRejected(t *testing.T) {
	f := newFixture(t)
	f.srv.addFolder("257", "1", "Projets")
	a := f.srv.add("2", time.Hour, "a")
	b := f.srv.add("2", 2*time.Hour, "b")
	f.run(t)

	f.queue(t, store.OpMove, "257", a)
	f.queue(t, store.OpRead, "", b)
	f.srv.actionErr = map[string]error{a: &carbonio.ServerError{Code: "service.PERM_DENIED"}}

	res := f.run(t)
	if res.Rejected != 1 || res.Sent != 1 || res.Pending != 0 {
		t.Fatalf("résultat = %+v", res)
	}
	f.assertSame(t) // a est revenu dans Réception, b est lu
	if m := f.local(t, a); m.FolderID != "2" {
		t.Fatalf("action refusée non annulée : %+v", m)
	}

	// Message supprimé entre-temps sur le serveur : refus aussi, sauf pour
	// une suppression (le but est atteint).
	f.srv.actionErr = nil
	f.srv.remove(b)
	f.queue(t, store.OpFlag, "", b)
	if res := f.run(t); res.Rejected != 1 {
		t.Fatalf("résultat = %+v", res)
	}
	f.assertSame(t)
}

func TestDeleteAlreadyGone(t *testing.T) {
	f := newFixture(t)
	a := f.srv.add("2", time.Hour, "a")
	f.run(t)
	f.queue(t, store.OpDelete, "", a)
	f.srv.remove(a)
	if res := f.run(t); res.Sent != 1 || res.Rejected != 0 {
		t.Fatalf("résultat = %+v", res)
	}
	f.assertSame(t)
}

// Faute passagère : nouvel essai avec délai ; les actions suivantes du même
// message attendent, les autres messages ne sont pas bloqués.
func TestActionTransientRetry(t *testing.T) {
	f := newFixture(t)
	a := f.srv.add("2", time.Hour, "a")
	b := f.srv.add("2", 2*time.Hour, "b")
	f.run(t)
	clock := now
	f.engine.Now = func() time.Time { return clock }

	f.queue(t, store.OpRead, "", a)
	f.queue(t, store.OpFlag, "", a)
	f.queue(t, store.OpFlag, "", b)
	f.srv.actionErr = map[string]error{a: &carbonio.ServerError{Code: "service.FAILURE"}}

	res := f.run(t)
	if res.Sent != 1 || res.Rejected != 0 || res.Pending != 2 {
		t.Fatalf("résultat = %+v", res)
	}
	if m := f.local(t, a); m.Flags != "f" {
		t.Fatalf("état local écrasé pendant l'attente : %+v", m)
	}
	// Avant le délai : rien n'est renvoyé.
	f.srv.actions = nil
	f.run(t)
	if len(f.srv.actions) != 0 {
		t.Fatalf("renvoyé avant le délai : %q", f.srv.actions)
	}

	f.srv.actionErr = nil
	clock = clock.Add(backoff(1))
	if res := f.run(t); res.Sent != 2 || res.Pending != 0 {
		t.Fatalf("résultat = %+v", res)
	}
	f.assertSame(t)

	// Échecs répétés : abandon après MaxAttempts.
	f.queue(t, store.OpUnflag, "", b)
	f.srv.actionErr = map[string]error{b: &carbonio.ServerError{Code: "service.FAILURE"}}
	rejected := 0
	for i := range MaxAttempts {
		rejected += f.run(t).Rejected
		clock = clock.Add(backoff(i + 1))
	}
	if rejected != 1 {
		t.Fatalf("refusées = %d", rejected)
	}
	f.assertSame(t)
}

// Une faute pendant la reconnexion n'est pas un refus de l'action.
func TestConnectFaultIsNotRejection(t *testing.T) {
	f := newFixture(t)
	a := f.srv.add("2", time.Hour, "a")
	f.run(t)
	f.queue(t, store.OpFlag, "", a)

	f.engine.Connect = func(context.Context, bool) (Remote, error) {
		return nil, &carbonio.ServerError{Code: "account.MAINTENANCE_MODE"}
	}
	f.engine.remote = nil
	res, err := f.engine.Run(context.Background())
	if err == nil || res.Rejected != 0 || res.Pending != 1 {
		t.Fatalf("err = %v, résultat = %+v", err, res)
	}
}

// Une action restée « en cours d'envoi » (appli arrêtée) est renvoyée.
func TestSendingResetAtStart(t *testing.T) {
	f := newFixture(t)
	a := f.srv.add("2", time.Hour, "a")
	f.run(t)
	f.queue(t, store.OpFlag, "", a)
	ctx := context.Background()
	acts, _ := f.engine.Mailbox.PendingActions(ctx, 10)
	f.engine.Mailbox.SetActionSending(ctx, acts[0].ID)

	statuses := make(chan Status, 10)
	lctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		f.engine.Loop(lctx, Every(time.Hour), func(s Status) { statuses <- s })
		close(done)
	}()
	<-statuses
	s := <-statuses
	cancel()
	<-done
	if s.Err != nil || s.Result.Sent != 1 {
		t.Fatalf("état = %+v", s)
	}
	f.assertSame(t)
}

// Le journal, même en debug, ne contient que des métadonnées.
func TestLogHasNoPersonalData(t *testing.T) {
	f := newFixture(t)
	var buf bytes.Buffer
	f.engine.Log = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	a := f.srv.add("2", time.Hour, "Objet confidentiel")
	b := f.srv.add("2", 2*time.Hour, "Autre objet")
	f.run(t)
	f.queue(t, store.OpFlag, "", a)
	f.queue(t, store.OpRead, "", b)
	f.srv.actionErr = map[string]error{
		a: &carbonio.ServerError{Code: "service.PERM_DENIED", Err: errors.New("permission denied for alice@example.test")},
		b: &carbonio.ServerError{Code: "service.FAILURE", Err: errors.New("failure for alice@example.test")},
	}
	f.run(t)
	f.srv.unreachable = true
	f.engine.Run(context.Background())

	out := buf.String()
	for _, secret := range []string{"@", "Objet", "objet", "extrait", "permission denied", "failure for"} {
		if strings.Contains(out, secret) {
			t.Fatalf("le journal contient %q :\n%s", secret, out)
		}
	}
	for _, want := range []string{"fault=service.PERM_DENIED", "fault=service.FAILURE", "err=unreachable", "passe de synchronisation"} {
		if !strings.Contains(out, want) {
			t.Fatalf("le journal ne contient pas %q :\n%s", want, out)
		}
	}
}
