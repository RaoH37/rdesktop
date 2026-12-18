package store

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestMigrationsAreIdempotent(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		open   func(string) (interface{ Close() error }, error)
		list   []migration
		tables []string
	}{
		"app": {
			open:   func(p string) (interface{ Close() error }, error) { return OpenApp(p) },
			list:   appMigrations,
			tables: []string{"preferences", "accounts"},
		},
		"mailbox": {
			open:   func(p string) (interface{ Close() error }, error) { return OpenMailbox(p) },
			list:   accountMigrations,
			tables: []string{"preferences", "secrets", "sync_queue", "sync_state"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "test.db")
			first, err := tc.open(path)
			if err != nil {
				t.Fatal(err)
			}
			first.Close()

			d, err := openDB(path, tc.list) // seconde ouverture : rien à réappliquer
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

func TestSecrets(t *testing.T) {
	ctx := context.Background()
	m, err := OpenMailbox(filepath.Join(t.TempDir(), "account.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	if _, ok, _ := m.GetSecret(ctx, "token"); ok {
		t.Fatal("secret inattendu")
	}
	m.SetSecret(ctx, "token", []byte{1})
	m.SetSecret(ctx, "token", []byte{2})
	if v, ok, err := m.GetSecret(ctx, "token"); err != nil || !ok || !bytes.Equal(v, []byte{2}) {
		t.Fatalf("GetSecret = %v ok:%v err:%v", v, ok, err)
	}
	m.DeleteSecret(ctx, "token")
	if _, ok, _ := m.GetSecret(ctx, "token"); ok {
		t.Fatal("secret non supprimé")
	}
}

// TestFTS5Available : FTS5 est présent dans le SQLite de modernc. L'appli ne
// l'utilise pas (métadonnées chiffrées), mais le test documente la capacité.
func TestFTS5Available(t *testing.T) {
	ctx := context.Background()
	db := openTestApp(t).SQL()

	if _, err := db.ExecContext(ctx, `CREATE VIRTUAL TABLE docs USING fts5(title, body)`); err != nil {
		t.Fatalf("FTS5 indisponible: %v", err)
	}
	db.ExecContext(ctx, `INSERT INTO docs(title, body) VALUES
		('Go', 'Un langage compilé'), ('SQLite', 'Une base avec recherche plein texte')`)

	var title string
	if err := db.QueryRowContext(ctx, `SELECT title FROM docs WHERE docs MATCH ?`, "recherche").Scan(&title); err != nil || title != "SQLite" {
		t.Fatalf("MATCH = %q, %v", title, err)
	}
}
