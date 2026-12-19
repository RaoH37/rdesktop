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

// Couleur d'un dossier : appliquée tout de suite en local, envoyée à la passe
// suivante (valeur lue dans la base), puis datée par la synchronisation.
func TestFolderColorAction(t *testing.T) {
	f := newFixture(t)
	f.srv.addFolder("10", "1", "Projets")
	f.run(t)
	ctx := context.Background()

	colors := func() map[string]Folder {
		fs, err := LoadFolders(ctx, f.engine.Mailbox, f.engine.Vault)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]Folder{}
		for _, x := range fs {
			m[x.ID] = x
		}
		return m
	}
	if got := colors()["10"]; !got.SyncedAt.Equal(now) {
		t.Fatalf("dernière synchro = %v, attendu %v", got.SyncedAt, now)
	}

	// Deux changements avant l'envoi : un seul envoi, de la dernière couleur.
	for _, c := range []string{"3", "#00AA00"} {
		if ok, err := QueueFolderColor(ctx, f.engine.Mailbox, f.engine.Vault, "10", c, now); err != nil || !ok {
			t.Fatalf("QueueFolderColor : %v %v", ok, err)
		}
	}
	if got := colors()["10"].Color; got != "#00AA00" {
		t.Fatalf("couleur locale = %q", got)
	}
	if ok, _ := QueueFolderColor(ctx, f.engine.Mailbox, f.engine.Vault, "999", "3", now); ok {
		t.Fatal("dossier absent accepté")
	}

	res := f.run(t)
	if res.Sent != 1 || !slices.Equal(f.srv.actions, []string{"color 10 #00AA00"}) {
		t.Fatalf("envoi : %+v, actions = %q", res, f.srv.actions)
	}
	if f.srv.folders["10"].RGB != "#00AA00" || colors()["10"].Color != "#00AA00" {
		t.Fatal("couleur non appliquée")
	}
}

// Tant que l'envoi n'est pas confirmé, la lecture ne remet pas la couleur du
// serveur ; un refus la rétablit.
func TestFolderColorPendingThenRejected(t *testing.T) {
	f := newFixture(t)
	f.srv.addFolder("10", "1", "Projets")
	f.srv.folders["10"].Color = 5
	f.run(t)
	ctx := context.Background()
	color := func() string {
		fs, _ := LoadFolders(ctx, f.engine.Mailbox, f.engine.Vault)
		for _, x := range fs {
			if x.ID == "10" {
				return x.Color
			}
		}
		return "?"
	}

	QueueFolderColor(ctx, f.engine.Mailbox, f.engine.Vault, "10", "1", now)
	f.srv.actionErr = map[string]error{"10": &carbonio.ServerError{Code: "service.FAILURE"}}
	if res := f.run(t); res.Sent != 0 || res.Pending != 1 {
		t.Fatalf("faute passagère : %+v", res)
	}
	if got := color(); got != "1" {
		t.Fatalf("couleur écrasée par la lecture : %q", got)
	}

	f.srv.actionErr = map[string]error{"10": &carbonio.ServerError{Code: "service.PERM_DENIED"}}
	f.engine.Now = func() time.Time { return now.Add(time.Hour) }
	if res := f.run(t); res.Rejected != 1 {
		t.Fatalf("refus : %+v", res)
	}
	if got := color(); got != "5" {
		t.Fatalf("couleur après refus = %q, attendu celle du serveur", got)
	}
}

func (f *fixture) tags(t *testing.T) map[string]Tag {
	t.Helper()
	tags, err := LoadTags(context.Background(), f.engine.Mailbox, f.engine.Vault)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]Tag{}
	for _, x := range tags {
		m[x.ID] = x
	}
	return m
}

// Modification et suppression d'un tag : tout de suite en base, puis envoi
// (nom et couleur lus dans la base, dernière valeur seulement).
func TestTagActions(t *testing.T) {
	f := newFixture(t)
	f.srv.tags["64"] = &carbonio.Tag{ID: "64", Name: "Important", Color: 5}
	f.srv.tags["65"] = &carbonio.Tag{ID: "65", Name: "Perso"}
	f.run(t)
	ctx := context.Background()
	mb, v := f.engine.Mailbox, f.engine.Vault

	n1, n2, c := "Urgent", "Très urgent", "#00AA00"
	for _, step := range []struct{ name, color *string }{{&n1, nil}, {&n2, &c}} {
		if ok, err := QueueTagUpdate(ctx, mb, v, "64", step.name, step.color, now); !ok || err != nil {
			t.Fatalf("QueueTagUpdate : %v %v", ok, err)
		}
	}
	if ok, err := QueueTagDelete(ctx, mb, "65", now); !ok || err != nil {
		t.Fatalf("QueueTagDelete : %v %v", ok, err)
	}
	if got := f.tags(t); len(got) != 1 || got["64"].Name != n2 || got["64"].Color != c {
		t.Fatalf("tags locaux = %+v", got)
	}

	res := f.run(t)
	want := []string{"tag rename 64", "tag color 64", "tag delete 65"}
	if res.Sent != 3 || !slices.Equal(f.srv.actions, want) {
		t.Fatalf("envoi : %+v, actions = %q", res, f.srv.actions)
	}
	if s := f.srv.tags["64"]; s.Name != n2 || s.RGB != c || f.srv.tags["65"] != nil {
		t.Fatalf("serveur : %+v %+v", s, f.srv.tags["65"])
	}
	if got := f.tags(t); len(got) != 1 || got["64"].Name != n2 {
		t.Fatalf("tags après synchro = %+v", got)
	}

	// Supprimé entre-temps sur le serveur : le but est atteint.
	f.srv.actions = nil
	QueueTagDelete(ctx, mb, "64", now)
	delete(f.srv.tags, "64")
	if res := f.run(t); res.Sent != 1 || res.Rejected != 0 {
		t.Fatalf("suppression déjà faite : %+v", res)
	}
}

// Tant que l'envoi n'est pas confirmé, la lecture garde le nom local et ne
// recrée pas un tag supprimé ; un refus rétablit l'état du serveur.
func TestTagActionPendingThenRejected(t *testing.T) {
	f := newFixture(t)
	f.srv.tags["64"] = &carbonio.Tag{ID: "64", Name: "Important"}
	f.srv.tags["65"] = &carbonio.Tag{ID: "65", Name: "Perso"}
	f.run(t)
	ctx := context.Background()
	mb, v := f.engine.Mailbox, f.engine.Vault

	name := "perso" // déjà pris (sans tenir compte de la casse) : refusé
	QueueTagUpdate(ctx, mb, v, "64", &name, nil, now)
	QueueTagDelete(ctx, mb, "65", now)
	f.srv.actionErr = map[string]error{
		"64": &carbonio.ServerError{Code: "service.FAILURE"},
		"65": &carbonio.ServerError{Code: "service.FAILURE"},
	}
	if res := f.run(t); res.Sent != 0 || res.Pending != 2 {
		t.Fatalf("faute passagère : %+v", res)
	}
	if got := f.tags(t); len(got) != 1 || got["64"].Name != "perso" {
		t.Fatalf("état local écrasé par la lecture : %+v", got)
	}

	f.srv.actionErr = nil
	f.engine.Now = func() time.Time { return now.Add(time.Hour) }
	res := f.run(t)
	if res.Rejected != 1 || res.Sent != 1 {
		t.Fatalf("envoi : %+v", res)
	}
	if got := f.tags(t); len(got) != 1 || got["64"].Name != "Important" {
		t.Fatalf("après refus = %+v, attendu l'état du serveur", got)
	}
}
