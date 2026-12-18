package store

import (
	"context"
	"database/sql"
	"errors"
)

// Mailbox est la base propre à un compte (account.db).
type Mailbox struct {
	*db
}

// OpenMailbox ouvre (ou crée) la base d'un compte et applique ses migrations.
func OpenMailbox(path string) (*Mailbox, error) {
	d, err := openDB(path, accountMigrations)
	if err != nil {
		return nil, err
	}
	return &Mailbox{d}, nil
}

// GetSecret lit une valeur de la table secrets (octets chiffrés).
// ok vaut false si la clé n'existe pas.
func (m *Mailbox) GetSecret(ctx context.Context, key string) (value []byte, ok bool, err error) {
	err = m.sql.QueryRowContext(ctx, `SELECT value FROM secrets WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return value, true, nil
}

// SetSecret écrit une valeur (déjà chiffrée) dans la table secrets.
func (m *Mailbox) SetSecret(ctx context.Context, key string, value []byte) error {
	_, err := m.sql.ExecContext(ctx, `
INSERT INTO secrets(key, value) VALUES (?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// DeleteSecret supprime une valeur de la table secrets.
func (m *Mailbox) DeleteSecret(ctx context.Context, key string) error {
	_, err := m.sql.ExecContext(ctx, `DELETE FROM secrets WHERE key = ?`, key)
	return err
}
