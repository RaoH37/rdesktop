package store

import (
	"context"
	"database/sql"
	"errors"
)

// GetSecret lit un secret du compte ; faux s'il n'existe pas. La base est
// chiffrée en entier : rien de plus à faire ici.
func (m *Mailbox) GetSecret(ctx context.Context, name string) (string, bool, error) {
	var v string
	err := m.sql.QueryRowContext(ctx, `SELECT value FROM secrets WHERE name = ?`, name).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

// SetSecret enregistre un secret du compte.
func (m *Mailbox) SetSecret(ctx context.Context, name, value string) error {
	_, err := m.sql.ExecContext(ctx,
		`INSERT INTO secrets(name, value) VALUES (?, ?) ON CONFLICT(name) DO UPDATE SET value = excluded.value`, name, value)
	return err
}

// DeleteSecret efface un secret du compte (aucune erreur s'il n'existe pas).
func (m *Mailbox) DeleteSecret(ctx context.Context, name string) error {
	_, err := m.sql.ExecContext(ctx, `DELETE FROM secrets WHERE name = ?`, name)
	return err
}
