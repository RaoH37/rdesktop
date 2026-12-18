package account

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RaoH37/rdesktop/internal/carbonio"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// fakeRemote : une boîte avec un dossier et un message. Le token est refusé
// quand la génération du serveur a changé (mot de passe changé).
type fakeRemote struct {
	gen    int
	server *atomic.Int32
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

func (f fakeRemote) Content(context.Context, string) (io.ReadCloser, error) {
	return nil, carbonio.ErrNotFound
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
	s.Remote = func(_ string, tok carbonio.Token) appsync.Remote {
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
	sess.StartSync(func(st appsync.Status) { statuses <- st }, nil)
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
