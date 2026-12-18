// Package store gère l'accès aux bases SQLite locales.
//
// Deux bases distinctes :
//   - app.db (une seule) : la liste des comptes et les préférences globales ;
//   - account.db (une par compte) : dossiers, messages, file de sync, secrets.
//
// Ce package ne fait aucun chiffrement : il stocke les octets (déjà chiffrés
// par internal/vault) que lui donnent les couches supérieures.
//
// Le driver est modernc.org/sqlite, en pur Go : aucune bibliothèque native.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // enregistre le driver "sqlite"
)

// db est la base commune aux deux types de bases.
type db struct {
	sql *sql.DB
}

func openDB(path string, migrations []migration) (*db, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("création du dossier de la base: %w", err)
	}
	// Pragmas appliqués par modernc à chaque connexion.
	dsn := path +
		"?_pragma=foreign_keys(1)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=busy_timeout(5000)"

	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("ouverture de %s: %w", path, err)
	}
	// Appli mono-utilisateur : une connexion évite toute contention d'écriture.
	sqlDB.SetMaxOpenConns(1)

	d := &db{sql: sqlDB}
	if err := migrate(context.Background(), sqlDB, migrations); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return d, nil
}

// Close ferme la base.
func (d *db) Close() error { return d.sql.Close() }

// SQL expose la connexion brute (tests, usages avancés).
func (d *db) SQL() *sql.DB { return d.sql }

// GetPref lit une préférence. ok vaut false si la clé n'existe pas.
func (d *db) GetPref(ctx context.Context, key string) (value string, ok bool, err error) {
	err = d.sql.QueryRowContext(ctx, `SELECT value FROM preferences WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

// SetPref écrit (ou remplace) une préférence.
func (d *db) SetPref(ctx context.Context, key, value string) error {
	_, err := d.sql.ExecContext(ctx, `
INSERT INTO preferences(key, value) VALUES (?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}
