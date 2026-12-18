// Package store gère l'accès à la base SQLite locale (ouverture, migrations, requêtes).
//
// Le driver est modernc.org/sqlite : une traduction en pur Go de SQLite,
// donc aucune bibliothèque native à fournir avec le binaire.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // enregistre le driver "sqlite" pour database/sql
)

// AppDirName est le nom du sous-dossier créé dans le répertoire de config utilisateur.
const AppDirName = "monapp"

// Store encapsule la connexion à la base.
type Store struct {
	db *sql.DB
}

// DefaultPath renvoie l'emplacement standard de la base :
//   - Linux   : ~/.config/monapp/monapp.db
//   - Windows : %AppData%\monapp\monapp.db
//   - macOS   : ~/Library/Application Support/monapp/monapp.db
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("répertoire de config introuvable: %w", err)
	}
	return filepath.Join(dir, AppDirName, AppDirName+".db"), nil
}

// Open ouvre (ou crée) la base au chemin donné et applique les migrations en attente.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("création du dossier de la base: %w", err)
	}

	// Les pragmas passés dans le DSN sont appliqués par modernc à chaque nouvelle connexion.
	dsn := path +
		"?_pragma=foreign_keys(1)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=busy_timeout(5000)"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("ouverture de la base: %w", err)
	}
	// Application desktop mono-utilisateur : une seule connexion évite toute
	// contention d'écriture (SQLITE_BUSY) sans coût notable.
	db.SetMaxOpenConns(1)

	s := &Store{db: db}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close ferme la base.
func (s *Store) Close() error { return s.db.Close() }

// DB expose la connexion brute (tests, usages avancés).
func (s *Store) DB() *sql.DB { return s.db }
