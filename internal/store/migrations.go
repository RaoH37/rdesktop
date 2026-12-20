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
	{
		version: 2,
		name:    "device_key",
		sql: `
-- DEK enveloppée par une clé d'appareil gardée dans le trousseau du système
-- (« se souvenir de moi sur cet ordinateur ») ; NULL : mot de passe demandé.
ALTER TABLE accounts ADD COLUMN device_key BLOB;`,
	},
}

// accountMigrations : schéma de account.db (fichier chiffré : tout est en
// clair à l'intérieur). Repris de zéro au passage au fichier chiffré (les
// bases précédentes, en clair, sont recréées : voir IsPlaintextDB).
var accountMigrations = []migration{
	{
		version: 1,
		name:    "init_chiffree",
		sql: `
CREATE TABLE preferences (
	key   TEXT PRIMARY KEY,
	value TEXT
);

-- File des actions locales à envoyer au serveur (outbox).
-- attempts : échecs déjà subis ; next_at (ms) : pas d'envoi avant ;
-- error : cause du dernier échec (code, jamais de donnée personnelle).
CREATE TABLE sync_queue (
	id         INTEGER PRIMARY KEY,
	entity     TEXT,
	entity_id  TEXT,
	payload    TEXT,
	status     TEXT,
	created_at INTEGER,
	attempts   INTEGER NOT NULL DEFAULT 0,
	next_at    INTEGER NOT NULL DEFAULT 0,
	error      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_sync_queue_status ON sync_queue(status, created_at);
CREATE INDEX idx_sync_queue_entity ON sync_queue(entity, entity_id, status);

-- Dossiers de mails. color : "#RRGGBB", "1"…"9" (palette) ou "".
-- server_modseq : i4ms renvoyé par le dernier GetFolderRequest ;
-- synced_modseq : i4ms jusqu'où les messages du dossier sont à jour (0 = jamais) ;
-- synced_at (ms) : fin de la dernière passe qui l'a trouvé à jour (0 = jamais).
CREATE TABLE folders (
	id            TEXT PRIMARY KEY,
	parent_id     TEXT NOT NULL DEFAULT '',
	name          TEXT NOT NULL,
	color         TEXT NOT NULL DEFAULT '',
	view          TEXT NOT NULL DEFAULT '',
	flags         TEXT NOT NULL DEFAULT '',
	unread        INTEGER NOT NULL DEFAULT 0,
	count         INTEGER NOT NULL DEFAULT 0,
	server_modseq INTEGER NOT NULL DEFAULT 0,
	synced_modseq INTEGER NOT NULL DEFAULT 0,
	synced_at     INTEGER NOT NULL DEFAULT 0
);

-- En-têtes des messages. num : clé entière stable (rowid de l'index plein
-- texte ; un VACUUM ne la change pas) ; id : ID du serveur.
-- sender : adresse JSON {"n","e"} ; recipients : JSON {"to":[…],"cc":[…]}
-- (Carbonio ne donne pas Cc dans une recherche) ; cc : liste JSON lue dans le
-- .eml, NULL s'il n'a pas été lu (remis à NULL quand la révision change).
-- date en ms ; tags : ID séparés par des virgules ;
-- body_rev : révision du .eml stocké, NULL s'il n'est pas téléchargé.
CREATE TABLE messages (
	num        INTEGER PRIMARY KEY,
	id         TEXT NOT NULL UNIQUE,
	folder_id  TEXT NOT NULL,
	date       INTEGER NOT NULL,
	size       INTEGER NOT NULL DEFAULT 0,
	flags      TEXT NOT NULL DEFAULT '',
	tags       TEXT NOT NULL DEFAULT '',
	modseq     INTEGER NOT NULL DEFAULT 0,
	rev        INTEGER NOT NULL DEFAULT 0,
	subject    TEXT NOT NULL DEFAULT '',
	sender     TEXT NOT NULL DEFAULT '{}',
	recipients TEXT NOT NULL DEFAULT '{}',
	fragment   TEXT NOT NULL DEFAULT '',
	cc         TEXT,
	body_rev   INTEGER
);
CREATE INDEX idx_messages_folder_date ON messages(folder_id, date DESC);
CREATE INDEX idx_messages_date ON messages(date DESC);

-- Index plein texte des en-têtes (objet, expéditeur, destinataires, extrait),
-- sans copie du texte (contentless) ; casse et accents ignorés. Tenu à jour
-- par les déclencheurs ci-dessous. Expéditeur et destinataires sont du JSON :
-- seules les valeurs (noms, adresses) sont indexées, pas les clés (texte
-- brut indexé tel quel s'il n'est pas du JSON).
CREATE VIRTUAL TABLE messages_fts USING fts5(
	subject, sender, recipients, fragment,
	content = '', contentless_delete = 1,
	tokenize = 'unicode61 remove_diacritics 2'
);
CREATE TRIGGER messages_fts_insert AFTER INSERT ON messages BEGIN
	INSERT INTO messages_fts(rowid, subject, sender, recipients, fragment)
	VALUES (new.num, new.subject,
		CASE WHEN json_valid(new.sender) THEN (SELECT group_concat(value, ' ') FROM json_tree(new.sender) WHERE type = 'text') ELSE new.sender END,
		concat_ws(' ', CASE WHEN json_valid(new.recipients) THEN (SELECT group_concat(value, ' ') FROM json_tree(new.recipients) WHERE type = 'text') ELSE new.recipients END,
			CASE WHEN json_valid(new.cc) THEN (SELECT group_concat(value, ' ') FROM json_tree(new.cc) WHERE type = 'text') ELSE new.cc END),
		new.fragment);
END;
CREATE TRIGGER messages_fts_delete AFTER DELETE ON messages BEGIN
	DELETE FROM messages_fts WHERE rowid = old.num;
END;
CREATE TRIGGER messages_fts_update AFTER UPDATE OF subject, sender, recipients, fragment, cc ON messages BEGIN
	DELETE FROM messages_fts WHERE rowid = old.num;
	INSERT INTO messages_fts(rowid, subject, sender, recipients, fragment)
	VALUES (new.num, new.subject,
		CASE WHEN json_valid(new.sender) THEN (SELECT group_concat(value, ' ') FROM json_tree(new.sender) WHERE type = 'text') ELSE new.sender END,
		concat_ws(' ', CASE WHEN json_valid(new.recipients) THEN (SELECT group_concat(value, ' ') FROM json_tree(new.recipients) WHERE type = 'text') ELSE new.recipients END,
			CASE WHEN json_valid(new.cc) THEN (SELECT group_concat(value, ' ') FROM json_tree(new.cc) WHERE type = 'text') ELSE new.cc END),
		new.fragment);
END;

-- Tags de la boîte ; unread et count : nombres de messages non lus et de
-- messages du tag ; color comme folders.color.
CREATE TABLE tags (
	id     TEXT PRIMARY KEY,
	name   TEXT NOT NULL,
	color  TEXT NOT NULL DEFAULT '',
	unread INTEGER NOT NULL DEFAULT 0,
	count  INTEGER NOT NULL DEFAULT 0
);

-- Recherches enregistrées dans le logiciel (jamais envoyées au serveur).
-- criteria : JSON (sync.Criteria) ; created (ms) ne sert qu'à départager
-- deux noms identiques.
CREATE TABLE saved_searches (
	id       TEXT PRIMARY KEY,
	name     TEXT NOT NULL,
	criteria TEXT NOT NULL,
	created  INTEGER NOT NULL
);`,
	},
	{
		version: 2,
		name:    "secrets",
		sql: `
-- Secrets du compte (base chiffrée) : jeton de connexion Carbonio gardé pour
-- « se souvenir de moi sur cet ordinateur » (account.Session.Remember).
CREATE TABLE secrets (
	name  TEXT PRIMARY KEY,
	value TEXT NOT NULL
);`,
	},
	{
		version: 3,
		name:    "outgoing",
		sql: `
-- Messages rédigés en attente d'envoi (boîte d'envoi) : destinataires, objet,
-- texte et pièces jointes (fichiers chiffrés du dossier outbox) en JSON
-- (sync.Draft). L'envoi passe par sync_queue (entité 'outgoing', entity_id =
-- num) ; la ligne est supprimée une fois le message envoyé.
-- AUTOINCREMENT : un numéro n'est jamais réutilisé (une action restée en
-- file ne peut pas viser un autre message).
CREATE TABLE outgoing (
	num     INTEGER PRIMARY KEY AUTOINCREMENT,
	draft   TEXT NOT NULL,
	created INTEGER NOT NULL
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
