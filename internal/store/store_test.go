package store

import (
	"context"
	"path/filepath"
	"testing"
)

func openTemp(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func TestMigrationsAreIdempotent(t *testing.T) {
	ctx := context.Background()
	s, path := openTemp(t)
	s.Close()

	// Une seconde ouverture ne doit rien réappliquer.
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("réouverture: %v", err)
	}
	defer s2.Close()

	var count int
	if err := s2.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != len(migrations) {
		t.Fatalf("schema_migrations: %d lignes, attendu %d", count, len(migrations))
	}
	v, err := s2.SchemaVersion(ctx)
	if err != nil || v != migrations[len(migrations)-1].version {
		t.Fatalf("SchemaVersion = %d, %v", v, err)
	}

	for _, table := range []string{"preferences", "sync_queue", "sync_state"} {
		var name string
		err := s2.DB().QueryRowContext(ctx,
			`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name)
		if err != nil {
			t.Errorf("table %s absente: %v", table, err)
		}
	}
}

func TestPreferences(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)

	if _, ok, err := s.GetPref(ctx, "absent"); err != nil || ok {
		t.Fatalf("GetPref(absent) = ok:%v err:%v", ok, err)
	}
	if err := s.SetPref(ctx, "k", "v1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPref(ctx, "k", "v2"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := s.GetPref(ctx, "k"); err != nil || !ok || v != "v2" {
		t.Fatalf("GetPref(k) = %q ok:%v err:%v", v, ok, err)
	}
}

func TestIncrementLaunchCount(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)

	for want := int64(1); want <= 3; want++ {
		got, err := s.IncrementLaunchCount(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("IncrementLaunchCount = %d, attendu %d", got, want)
		}
	}
	if v, _, _ := s.GetPref(ctx, LaunchCountKey); v != "3" {
		t.Fatalf("valeur stockée = %q, attendu \"3\"", v)
	}
}

// TestFTS5Available vérifie que le build de SQLite embarqué par modernc
// inclut FTS5 (recherche plein texte). Pas encore utilisé par l'appli.
func TestFTS5Available(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	db := s.DB()

	if _, err := db.ExecContext(ctx,
		`CREATE VIRTUAL TABLE docs USING fts5(title, body)`); err != nil {
		t.Fatalf("FTS5 indisponible: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
INSERT INTO docs(title, body) VALUES
	('Go',     'Un langage compilé avec un excellent outillage'),
	('SQLite', 'Une base embarquée, ici avec la recherche plein texte')`); err != nil {
		t.Fatal(err)
	}

	rows, err := db.QueryContext(ctx,
		`SELECT title FROM docs WHERE docs MATCH ? ORDER BY rank`, "recherche")
	if err != nil {
		t.Fatalf("requête MATCH: %v", err)
	}
	defer rows.Close()

	var titles []string
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			t.Fatal(err)
		}
		titles = append(titles, title)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(titles) != 1 || titles[0] != "SQLite" {
		t.Fatalf("MATCH 'recherche' = %v, attendu [SQLite]", titles)
	}
}
