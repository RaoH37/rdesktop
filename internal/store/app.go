package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// AppDirName est le nom du dossier de l'appli dans le répertoire de config.
const AppDirName = "rdesktop"

// ErrNotFound : l'élément demandé n'existe pas.
var ErrNotFound = errors.New("store: introuvable")

// ErrDuplicate : un compte avec cet email existe déjà.
var ErrDuplicate = errors.New("store: compte déjà existant")

// DefaultRoot renvoie le dossier racine des données :
// ~/.config/rdesktop (Linux), %AppData%\rdesktop (Windows),
// ~/Library/Application Support/rdesktop (macOS).
func DefaultRoot() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("répertoire de config introuvable: %w", err)
	}
	return filepath.Join(dir, AppDirName), nil
}

// App est la base globale app.db.
type App struct {
	*db
}

// Account est un compte enregistré. Les champs KDF et WrappedKey sont
// opaques pour ce package (voir internal/vault).
type Account struct {
	ID         string
	Email      string
	SOAPURL    string
	MailDir    string // dossier des .eml chiffrés
	KDFAlgo    string
	KDFIter    int
	KDFSalt    []byte
	WrappedKey []byte
	// DeviceKey : DEK enveloppée par la clé d'appareil du trousseau (nil :
	// le compte ne se souvient pas de cet ordinateur).
	DeviceKey  []byte
	CreatedAt  time.Time
	LastUsedAt time.Time // zéro si jamais ouvert
}

// OpenApp ouvre (ou crée) app.db et applique ses migrations.
func OpenApp(path string) (*App, error) {
	d, err := openDB(path, nil, appMigrations)
	if err != nil {
		return nil, err
	}
	return &App{d}, nil
}

const accountColumns = `id, email, soap_url, mail_dir, kdf_algo, kdf_iter, kdf_salt, wrapped_key, created_at, last_used_at`

// selectColumns : accountColumns et les colonnes ajoutées ensuite.
const selectColumns = accountColumns + `, device_key`

func scanAccount(row interface{ Scan(...any) error }) (Account, error) {
	var a Account
	var created, used int64
	err := row.Scan(&a.ID, &a.Email, &a.SOAPURL, &a.MailDir, &a.KDFAlgo, &a.KDFIter,
		&a.KDFSalt, &a.WrappedKey, &created, &used, &a.DeviceKey)
	a.CreatedAt = time.Unix(created, 0)
	if used > 0 {
		a.LastUsedAt = time.Unix(used, 0)
	}
	return a, err
}

// ListAccounts renvoie les comptes, le plus récemment utilisé en premier.
func (a *App) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := a.sql.QueryContext(ctx,
		`SELECT `+selectColumns+` FROM accounts ORDER BY last_used_at DESC, email`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Account
	for rows.Next() {
		acc, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, acc)
	}
	return list, rows.Err()
}

// GetAccount renvoie un compte par son ID, ou ErrNotFound.
func (a *App) GetAccount(ctx context.Context, id string) (Account, error) {
	acc, err := scanAccount(a.sql.QueryRowContext(ctx,
		`SELECT `+selectColumns+` FROM accounts WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	return acc, err
}

// InsertAccount enregistre un nouveau compte. ErrDuplicate si l'email existe déjà.
func (a *App) InsertAccount(ctx context.Context, acc Account) error {
	var exists int
	if err := a.sql.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM accounts WHERE email = ?`, acc.Email).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		return ErrDuplicate
	}
	_, err := a.sql.ExecContext(ctx, `INSERT INTO accounts(`+accountColumns+`)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		acc.ID, acc.Email, acc.SOAPURL, acc.MailDir, acc.KDFAlgo, acc.KDFIter,
		acc.KDFSalt, acc.WrappedKey, acc.CreatedAt.Unix(), unixOrZero(acc.LastUsedAt))
	return err
}

// UpdateAccountKey remplace la DEK enveloppée (changement de mot de passe).
func (a *App) UpdateAccountKey(ctx context.Context, id, algo string, iter int, salt, wrapped []byte) error {
	return a.execOne(ctx, `UPDATE accounts SET kdf_algo = ?, kdf_iter = ?, kdf_salt = ?, wrapped_key = ? WHERE id = ?`,
		algo, iter, salt, wrapped, id)
}

// SetDeviceKey enregistre la DEK enveloppée par la clé d'appareil (nil :
// l'efface).
func (a *App) SetDeviceKey(ctx context.Context, id string, wrapped []byte) error {
	return a.execOne(ctx, `UPDATE accounts SET device_key = ? WHERE id = ?`, wrapped, id)
}

// TouchAccount enregistre la date de dernière ouverture.
func (a *App) TouchAccount(ctx context.Context, id string, at time.Time) error {
	return a.execOne(ctx, `UPDATE accounts SET last_used_at = ? WHERE id = ?`, at.Unix(), id)
}

// DeleteAccount supprime l'enregistrement du compte (pas ses fichiers).
func (a *App) DeleteAccount(ctx context.Context, id string) error {
	return a.execOne(ctx, `DELETE FROM accounts WHERE id = ?`, id)
}

func (a *App) execOne(ctx context.Context, query string, args ...any) error {
	res, err := a.sql.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}
