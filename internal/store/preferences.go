package store

import (
	"context"
	"database/sql"
	"errors"
)

// LaunchCountKey est la clé de preferences qui compte les lancements de l'appli.
const LaunchCountKey = "launch_count"

// GetPref lit une préférence. ok vaut false si la clé n'existe pas.
func (s *Store) GetPref(ctx context.Context, key string) (value string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT value FROM preferences WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

// SetPref écrit (ou remplace) une préférence.
func (s *Store) SetPref(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO preferences(key, value) VALUES (?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// IncrementLaunchCount incrémente le compteur de lancements et renvoie la
// nouvelle valeur. Une seule requête (upsert + RETURNING), donc atomique.
func (s *Store) IncrementLaunchCount(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `
INSERT INTO preferences(key, value) VALUES (?, '1')
ON CONFLICT(key) DO UPDATE SET value = CAST(value AS INTEGER) + 1
RETURNING CAST(value AS INTEGER)`, LaunchCountKey).Scan(&n)
	return n, err
}
