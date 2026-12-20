// Package store gère l'accès aux bases SQLite locales.
//
// Deux bases distinctes :
//   - app.db (une seule, en clair) : la liste des comptes et les préférences
//     d'interface, lisibles avant tout déverrouillage ;
//   - account.db (une par compte) : dossiers, messages, tags, file de sync,
//     recherches. Le fichier entier est chiffré (VFS adiantum de
//     ncruces/go-sqlite3, blocs de 4 Kio, journal WAL compris) par une clé
//     propre au compte (vault.DatabaseKey) ; à l'intérieur tout est en clair,
//     donc interrogeable en SQL (index plein texte FTS5 compris).
//
// Le driver est github.com/ncruces/go-sqlite3 : SQLite traduit en Go, aucune
// bibliothèque native.
package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
	_ "github.com/ncruces/go-sqlite3/vfs/adiantum" // enregistre le VFS "adiantum"
)

// KeySize : taille de la clé d'une base chiffrée.
const KeySize = 32

// db est la base commune aux deux types de bases.
type db struct {
	sql *sql.DB
}

// openDB ouvre (ou crée) la base path ; key nil : base en clair.
func openDB(path string, key []byte, migrations []migration) (*db, error) {
	if key != nil && len(key) != KeySize {
		return nil, fmt.Errorf("clé de base de %d octets (%d attendus)", len(key), KeySize)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("création du dossier de la base: %w", err)
	}
	dsn := fileURI(path)
	// Réglages de chaque connexion, dans cet ordre : la clé avant tout accès
	// au fichier ; fichiers temporaires en mémoire (jamais sur le disque).
	// driver.Open n'a qu'une fonction d'initialisation (la seconde est
	// appelée à la fermeture).
	init := []string{
		"PRAGMA temp_store = memory",
		"PRAGMA foreign_keys = on",
		"PRAGMA busy_timeout = 5000",
		"PRAGMA journal_mode = wal",
	}
	if key != nil {
		dsn += "?vfs=adiantum"
		init = append([]string{"PRAGMA hexkey = '" + hex.EncodeToString(key) + "'"}, init...)
	}
	sqlDB, err := driver.Open(dsn, func(c *sqlite3.Conn) error {
		for _, p := range init {
			if err := c.Exec(p); err != nil {
				return fmt.Errorf("%s: %w", strings.Fields(p)[1], err)
			}
		}
		return fts5.Register(c)
	})
	if err != nil {
		return nil, fmt.Errorf("ouverture de %s: %w", filepath.Base(path), err)
	}
	// Appli mono-utilisateur : une connexion évite toute contention d'écriture.
	sqlDB.SetMaxOpenConns(1)

	d := &db{sql: sqlDB}
	if err := migrate(context.Background(), sqlDB, migrations); err != nil {
		sqlDB.Close()
		if errors.Is(err, sqlite3.NOTADB) {
			err = ErrWrongKey
		}
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return d, nil
}

// ErrWrongKey : la base ne se lit pas avec cette clé (autre clé, fichier
// abîmé, ou base d'avant le chiffrement du fichier : voir IsPlaintextDB).
var ErrWrongKey = errors.New("store: base illisible avec cette clé")

// fileURI : URI SQLite du fichier path (« file:///… », Windows compris).
func fileURI(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // C:/… → /C:/…
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// IsPlaintextDB indique si path est une base SQLite en clair (en-tête lisible) :
// base d'une version d'avant le chiffrement du fichier. Faux si le fichier
// n'existe pas.
func IsPlaintextDB(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 16)
	n, _ := f.Read(head)
	return n == 16 && string(head) == "SQLite format 3\x00"
}

// RemoveDB supprime la base path et ses fichiers annexes (-wal, -shm).
func RemoveDB(path string) error {
	var errs []error
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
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
