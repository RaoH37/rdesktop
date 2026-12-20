package keystore

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"testing"
)

func TestMemory(t *testing.T) {
	var s Memory
	testStore(t, &s, "account:1")
}

// TestSystem écrit dans le vrai trousseau de l'utilisateur : seulement avec
// RDESKTOP_KEYSTORE_TEST=1 (go test ./... reste sans effet de bord).
func TestSystem(t *testing.T) {
	if os.Getenv("RDESKTOP_KEYSTORE_TEST") != "1" {
		t.Skip("RDESKTOP_KEYSTORE_TEST=1 pour tester le trousseau du système")
	}
	id := make([]byte, 6)
	rand.Read(id)
	testStore(t, System(t.TempDir()), "test:"+hex.EncodeToString(id))
}

func testStore(t *testing.T, s Store, name string) {
	t.Helper()
	t.Cleanup(func() { s.Delete(name) })
	if _, err := s.Get(name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("absent : %v", err)
	}
	secret := []byte{0, 1, 2, 0xff, 'x'}
	if err := s.Set(name, secret); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(name)
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("relu : %x, %v", got, err)
	}
	if err := s.Set(name, []byte("autre")); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(name); string(got) != "autre" {
		t.Fatalf("remplacé : %q", got)
	}
	if err := s.Delete(name); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("supprimé : %v", err)
	}
	if err := s.Delete(name); err != nil {
		t.Fatalf("seconde suppression : %v", err)
	}
}
