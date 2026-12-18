package store

import (
	"context"
	"fmt"
	"time"
)

// migration est une étape de schéma. Règle : ne jamais modifier une migration
// déjà publiée, toujours en ajouter une nouvelle à la fin avec version+1.
type migration struct {
	version int
	name    string
	sql     string
}

var migrations = []migration{
	{
		version: 1,
		name:    "init",
		sql: `
CREATE TABLE preferences (
	key   TEXT PRIMARY KEY,
	value TEXT
);

CREATE TABLE sync_queue (
	id         INTEGER PRIMARY KEY,
	entity     TEXT,
	entity_id  TEXT,
	payload    TEXT,
	status     TEXT,
	created_at INTEGER
);
CREATE INDEX idx_sync_queue_status ON sync_queue(status, created_at);

CREATE TABLE sync_state (
	key   TEXT PRIMARY KEY,
	value TEXT
);`,
	},
}

// migrate applique, dans l'ordre, les migrations dont la version n'est pas
// encore enregistrée dans schema_migrations. Chaque migration tourne dans sa
// propre transaction : en cas d'échec, la base reste dans l'état précédent.
func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
	version    INTEGER PRIMARY KEY,
	name       TEXT NOT NULL,
	applied_at INTEGER NOT NULL
)`); err != nil {
		return fmt.Errorf("création de schema_migrations: %w", err)
	}

	var current int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&current); err != nil {
		return fmt.Errorf("lecture de la version du schéma: %w", err)
	}

	for _, m := range migrations {
		if m.version <= current {
			continue
		}
		if err := s.apply(ctx, m); err != nil {
			return fmt.Errorf("migration %d (%s): %w", m.version, m.name, err)
		}
	}
	return nil
}

func (s *Store) apply(ctx context.Context, m migration) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // sans effet après Commit

	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations(version, name, applied_at) VALUES (?, ?, ?)`,
		m.version, m.name, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// SchemaVersion renvoie la dernière version de migration appliquée.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&v)
	return v, err
}
