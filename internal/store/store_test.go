package store

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMigrationsAreIdempotent(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		open   func(string) (interface{ Close() error }, error)
		list   []migration
		key    []byte
		tables []string
	}{
		"app": {
			open:   func(p string) (interface{ Close() error }, error) { return OpenApp(p) },
			list:   appMigrations,
			tables: []string{"preferences", "accounts"},
		},
		"mailbox": {
			open:   func(p string) (interface{ Close() error }, error) { return OpenMailbox(p, testKey) },
			list:   accountMigrations,
			key:    testKey,
			tables: []string{"preferences", "sync_queue", "folders", "messages", "messages_fts", "tags", "saved_searches"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "test.db")
			first, err := tc.open(path)
			if err != nil {
				t.Fatal(err)
			}
			first.Close()

			d, err := openDB(path, tc.key, tc.list) // seconde ouverture : rien à réappliquer
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()

			var count int
			d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count)
			if count != len(tc.list) {
				t.Fatalf("schema_migrations: %d lignes, attendu %d", count, len(tc.list))
			}
			for _, table := range tc.tables {
				var n string
				if err := d.sql.QueryRowContext(ctx,
					`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil {
					t.Errorf("table %s absente", table)
				}
			}
		})
	}
}

func openTestApp(t *testing.T) *App {
	t.Helper()
	a, err := OpenApp(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

func TestPreferences(t *testing.T) {
	ctx := context.Background()
	a := openTestApp(t)

	if _, ok, err := a.GetPref(ctx, "absent"); err != nil || ok {
		t.Fatalf("GetPref(absent) = ok:%v err:%v", ok, err)
	}
	a.SetPref(ctx, "k", "v1")
	a.SetPref(ctx, "k", "v2")
	if v, ok, err := a.GetPref(ctx, "k"); err != nil || !ok || v != "v2" {
		t.Fatalf("GetPref(k) = %q ok:%v err:%v", v, ok, err)
	}
}

func TestAccounts(t *testing.T) {
	ctx := context.Background()
	a := openTestApp(t)

	acc := Account{
		ID: "id1", Email: "alice@example.test", SOAPURL: "https://mail.example.test/service/soap",
		MailDir: "/tmp/mail", KDFAlgo: "pbkdf2-sha256", KDFIter: 1000,
		KDFSalt: []byte{1, 2}, WrappedKey: []byte{3, 4}, CreatedAt: time.Unix(100, 0),
	}
	if err := a.InsertAccount(ctx, acc); err != nil {
		t.Fatal(err)
	}
	dup := acc
	dup.ID, dup.Email = "id2", "ALICE@example.test" // email insensible à la casse
	if err := a.InsertAccount(ctx, dup); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("doublon : err = %v", err)
	}

	bob := acc
	bob.ID, bob.Email = "id3", "bob@example.test"
	a.InsertAccount(ctx, bob)
	if err := a.TouchAccount(ctx, "id3", time.Unix(200, 0)); err != nil {
		t.Fatal(err)
	}

	list, err := a.ListAccounts(ctx)
	if err != nil || len(list) != 2 || list[0].ID != "id3" {
		t.Fatalf("ListAccounts = %+v, %v (bob, utilisé récemment, doit être premier)", list, err)
	}

	if err := a.UpdateAccountKey(ctx, "id1", "pbkdf2-sha256", 2000, []byte{9}, []byte{8}); err != nil {
		t.Fatal(err)
	}
	got, err := a.GetAccount(ctx, "id1")
	if err != nil || got.KDFIter != 2000 || !bytes.Equal(got.WrappedKey, []byte{8}) || !got.LastUsedAt.IsZero() {
		t.Fatalf("GetAccount = %+v, %v", got, err)
	}

	if err := a.DeleteAccount(ctx, "id1"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.GetAccount(ctx, "id1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("après suppression : err = %v", err)
	}
}

// testKey : clé des bases de compte dans les tests.
var testKey = bytes.Repeat([]byte{7}, KeySize)

// TestMailboxEncrypted : le fichier de la base d'un compte (et son journal
// WAL, base ouverte) ne contient rien en clair ; une autre clé ne l'ouvre pas.
func TestMailboxEncrypted(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "account.db")
	m, err := OpenMailbox(path, testKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.UpsertMessages(ctx, []Message{{ID: "1", FolderID: "2", Date: 1,
		Subject: "marqueur-objet", Sender: `{"e":"alice@example.test"}`, Fragment: "marqueur-extrait"}}); err != nil {
		t.Fatal(err)
	}
	leaks := func(when string) {
		t.Helper()
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			raw, _ := os.ReadFile(filepath.Join(dir, e.Name()))
			for _, w := range []string{"marqueur", "alice@example.test", "SQLite format"} {
				if bytes.Contains(raw, []byte(w)) {
					t.Errorf("%s : %q en clair dans %s", when, w, e.Name())
				}
			}
		}
	}
	leaks("base ouverte")
	m.Close()
	leaks("base fermée")
	if IsPlaintextDB(path) {
		t.Fatal("base chiffrée vue comme en clair")
	}

	other := bytes.Repeat([]byte{8}, KeySize)
	if _, err := OpenMailbox(path, other); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("autre clé : %v", err)
	}
	if _, err := OpenMailbox(path, nil); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("sans clé : %v", err)
	}
	m, err = OpenMailbox(path, testKey)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if got, err := m.GetMessage(ctx, "1"); err != nil || got.Subject != "marqueur-objet" {
		t.Fatalf("relu : %+v, %v", got, err)
	}
}

// TestPlaintextDB : une base en clair (app.db, ou base de compte d'avant le
// chiffrement du fichier) est reconnue, puis supprimée avec ses annexes.
func TestPlaintextDB(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.db")
	a, err := OpenApp(path)
	if err != nil {
		t.Fatal(err)
	}
	a.Close()
	if !IsPlaintextDB(path) || IsPlaintextDB(filepath.Join(dir, "absente.db")) {
		t.Fatal("IsPlaintextDB")
	}
	if _, err := OpenMailbox(path, testKey); !errors.Is(err, ErrWrongKey) {
		t.Fatalf("base en clair ouverte avec une clé : %v", err)
	}
	os.WriteFile(path+"-wal", []byte("x"), 0o600)
	if err := RemoveDB(path); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("restent : %v", entries)
	}
	if err := RemoveDB(path); err != nil {
		t.Fatalf("seconde suppression : %v", err)
	}
}

func TestSecretsAndDeviceKey(t *testing.T) {
	ctx := context.Background()
	m, err := OpenMailbox(filepath.Join(t.TempDir(), "account.db"), testKey)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, ok, err := m.GetSecret(ctx, "token"); ok || err != nil {
		t.Fatalf("absent : %v %v", ok, err)
	}
	m.SetSecret(ctx, "token", "a")
	m.SetSecret(ctx, "token", "b")
	if v, ok, _ := m.GetSecret(ctx, "token"); !ok || v != "b" {
		t.Fatalf("relu : %q", v)
	}
	if err := m.DeleteSecret(ctx, "token"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := m.GetSecret(ctx, "token"); ok {
		t.Fatal("non effacé")
	}

	a := openTestApp(t)
	acc := Account{ID: "a1", Email: "alice@example.test", SOAPURL: "u", MailDir: "d", KDFAlgo: "x", KDFIter: 1,
		KDFSalt: []byte{1}, WrappedKey: []byte{2}, CreatedAt: time.Unix(1, 0)}
	if err := a.InsertAccount(ctx, acc); err != nil {
		t.Fatal(err)
	}
	if got, _ := a.GetAccount(ctx, "a1"); got.DeviceKey != nil {
		t.Fatal("clé d'appareil par défaut")
	}
	a.SetDeviceKey(ctx, "a1", []byte{9})
	if got, _ := a.GetAccount(ctx, "a1"); len(got.DeviceKey) != 1 {
		t.Fatal("clé d'appareil non enregistrée")
	}
	a.SetDeviceKey(ctx, "a1", nil)
	if l, _ := a.ListAccounts(ctx); l[0].DeviceKey != nil {
		t.Fatal("clé d'appareil non effacée")
	}
}
