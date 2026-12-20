package store

import (
	"context"
	"database/sql"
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

// appMigrations : schéma de app.db.
var appMigrations = []migration{
	{
		version: 1,
		name:    "accounts",
		sql: `
CREATE TABLE preferences (
	key   TEXT PRIMARY KEY,
	value TEXT
);

-- Un compte Carbonio. L'email et l'URL restent en clair : ils sont affichés
-- avant le déverrouillage. wrapped_key est la DEK chiffrée par le mot de passe.
CREATE TABLE accounts (
	id           TEXT PRIMARY KEY,
	email        TEXT NOT NULL UNIQUE COLLATE NOCASE,
	soap_url     TEXT NOT NULL,
	mail_dir     TEXT NOT NULL,
	kdf_algo     TEXT NOT NULL,
	kdf_iter     INTEGER NOT NULL,
	kdf_salt     BLOB NOT NULL,
	wrapped_key  BLOB NOT NULL,
	created_at   INTEGER NOT NULL,
	last_used_at INTEGER NOT NULL DEFAULT 0
);`,
	},
}

// accountMigrations : schéma de account.db.
var accountMigrations = []migration{
	{
		version: 1,
		name:    "init",
		sql: `
CREATE TABLE preferences (
	key   TEXT PRIMARY KEY,
	value TEXT
);

-- Valeurs sensibles (authToken…), toujours chiffrées par la DEK du compte.
CREATE TABLE secrets (
	key   TEXT PRIMARY KEY,
	value BLOB NOT NULL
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
	{
		version: 2,
		name:    "folders_messages",
		sql: `
-- Dossiers de mails. name est chiffré par la DEK.
-- server_modseq : i4ms renvoyé par le dernier GetFolderRequest ;
-- synced_modseq : i4ms jusqu'où les messages du dossier sont à jour
-- (0 = jamais synchronisé).
CREATE TABLE folders (
	id            TEXT PRIMARY KEY,
	parent_id     TEXT NOT NULL DEFAULT '',
	name          BLOB NOT NULL,
	view          TEXT NOT NULL DEFAULT '',
	flags         TEXT NOT NULL DEFAULT '',
	unread        INTEGER NOT NULL DEFAULT 0,
	count         INTEGER NOT NULL DEFAULT 0,
	server_modseq INTEGER NOT NULL DEFAULT 0,
	synced_modseq INTEGER NOT NULL DEFAULT 0
);

-- En-têtes des messages. subject, sender, recipients et fragment sont
-- chiffrés ; date (ms), taille, drapeaux et tags restent en clair pour trier.
-- body_rev : révision du .eml stocké, NULL s'il n'est pas téléchargé.
CREATE TABLE messages (
	id         TEXT PRIMARY KEY,
	folder_id  TEXT NOT NULL,
	date       INTEGER NOT NULL,
	size       INTEGER NOT NULL DEFAULT 0,
	flags      TEXT NOT NULL DEFAULT '',
	tags       TEXT NOT NULL DEFAULT '',
	modseq     INTEGER NOT NULL DEFAULT 0,
	rev        INTEGER NOT NULL DEFAULT 0,
	subject    BLOB,
	sender     BLOB,
	recipients BLOB,
	fragment   BLOB,
	body_rev   INTEGER
);
CREATE INDEX idx_messages_folder_date ON messages(folder_id, date DESC);
CREATE INDEX idx_messages_date ON messages(date DESC);`,
	},
	{
		version: 3,
		name:    "sync_queue_retry",
		sql: `
-- File des actions locales à envoyer au serveur (outbox).
-- attempts : échecs déjà subis ; next_at (ms) : pas d'envoi avant ;
-- error : cause du dernier échec (code, jamais de donnée personnelle).
ALTER TABLE sync_queue ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sync_queue ADD COLUMN next_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sync_queue ADD COLUMN error TEXT NOT NULL DEFAULT '';
CREATE INDEX idx_sync_queue_entity ON sync_queue(entity, entity_id, status);`,
	},
	{
		version: 4,
		name:    "folder_color",
		sql: `
-- Couleur du dossier choisie dans Carbonio, chiffrée (voir sync.sealFolder).
ALTER TABLE folders ADD COLUMN color BLOB;`,
	},
	{
		version: 5,
		name:    "folder_synced_at",
		sql: `
-- Dernière synchronisation du dossier (ms) : fin de la dernière passe qui l'a
-- trouvé à jour avec le serveur. 0 : jamais.
ALTER TABLE folders ADD COLUMN synced_at INTEGER NOT NULL DEFAULT 0;`,
	},
	{
		version: 6,
		name:    "tags",
		sql: `
-- Tags de la boîte. name et color sont chiffrés (voir sync.sealTag) ;
-- unread et count : nombres de messages non lus et de messages du tag.
CREATE TABLE tags (
	id     TEXT PRIMARY KEY,
	name   BLOB NOT NULL,
	color  BLOB NOT NULL,
	unread INTEGER NOT NULL DEFAULT 0,
	count  INTEGER NOT NULL DEFAULT 0
);`,
	},
	{
		version: 7,
		name:    "reread_recipients",
		sql: `
-- Les recherches ne demandaient pas les destinataires (recipients vide) :
-- relecture complète de chaque dossier à la passe suivante.
UPDATE folders SET synced_modseq = 0;`,
	},
	{
		version: 8,
		name:    "message_cc",
		sql: `
-- Destinataires en copie lus dans le .eml (Carbonio ne les donne pas dans une
-- recherche), chiffrés (voir sync.sealCc). NULL : .eml pas encore lu ; remis à
-- NULL quand la révision du message change.
ALTER TABLE messages ADD COLUMN cc BLOB;`,
	},
	{
		version: 9,
		name:    "saved_searches",
		sql: `
-- Recherches enregistrées dans le logiciel (jamais envoyées au serveur).
-- name et criteria sont chiffrés (voir sync.sealSavedSearch) ; created (ms)
-- ne sert qu'à départager deux noms identiques.
CREATE TABLE saved_searches (
	id       TEXT PRIMARY KEY,
	name     BLOB NOT NULL,
	criteria BLOB NOT NULL,
	created  INTEGER NOT NULL
);`,
	},
}

// migrate applique dans l'ordre les migrations pas encore enregistrées dans
// schema_migrations, chacune dans sa propre transaction.
func migrate(ctx context.Context, db *sql.DB, migrations []migration) error {
	if _, err := db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
	version    INTEGER PRIMARY KEY,
	name       TEXT NOT NULL,
	applied_at INTEGER NOT NULL
)`); err != nil {
		return fmt.Errorf("création de schema_migrations: %w", err)
	}

	current, err := schemaVersion(ctx, db)
	if err != nil {
		return err
	}
	for _, m := range migrations {
		if m.version <= current {
			continue
		}
		if err := apply(ctx, db, m); err != nil {
			return fmt.Errorf("migration %d (%s): %w", m.version, m.name, err)
		}
	}
	return nil
}

func apply(ctx context.Context, db *sql.DB, m migration) error {
	tx, err := db.BeginTx(ctx, nil)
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

func schemaVersion(ctx context.Context, db *sql.DB) (int, error) {
	var v int
	err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&v)
	return v, err
}
