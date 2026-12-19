package store

import (
	"context"
	"database/sql"
	"errors"
)

// Tag est une ligne de la table tags. Name et Color sont chiffrés.
type Tag struct {
	ID     string
	Name   []byte
	Color  []byte
	Unread int
	Count  int
}

// tagPendingGuard : vrai si le tag ? a une action pas encore confirmée par
// le serveur : la lecture garde son nom et sa couleur locaux.
const tagPendingGuard = `EXISTS (SELECT 1 FROM sync_queue
	WHERE entity = 'tag' AND entity_id = ? AND status IN ('pending', 'sending'))`

// Payloads des actions sur un tag : l'opération seule, le nom et la couleur
// restent chiffrés dans la table tags.
const (
	tagRenamePayload = `{"op":"rename"}`
	tagColorPayload  = `{"op":"color"}`
	tagDeletePayload = `{"op":"delete"}`
)

// ListTags renvoie tous les tags.
func (m *Mailbox) ListTags(ctx context.Context) ([]Tag, error) {
	return m.queryTags(ctx, `ORDER BY id`)
}

// GetTag renvoie un tag, ErrNotFound s'il n'existe pas.
func (m *Mailbox) GetTag(ctx context.Context, id string) (Tag, error) {
	tags, err := m.queryTags(ctx, `WHERE id = ?`, id)
	if err != nil {
		return Tag{}, err
	}
	if len(tags) == 0 {
		return Tag{}, ErrNotFound
	}
	return tags[0], nil
}

func (m *Mailbox) queryTags(ctx context.Context, where string, args ...any) ([]Tag, error) {
	rows, err := m.sql.QueryContext(ctx, `SELECT id, name, color, unread, count FROM tags `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Tag
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.ID, &t.Name, &t.Color, &t.Unread, &t.Count); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ReplaceTags enregistre la liste complète des tags du serveur : insère ou
// met à jour chacun, puis supprime ceux qui n'y sont plus. Un tag dont la
// suppression attend d'être envoyée n'est pas recréé ; un tag modifié
// localement garde son nom et sa couleur jusqu'à l'envoi.
func (m *Mailbox) ReplaceTags(ctx context.Context, tags []Tag) error {
	tx, err := m.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	deleting, err := queryStrings(ctx, tx, `SELECT entity_id FROM sync_queue
WHERE entity = ? AND payload = ? AND status IN (?, ?)`, EntityTag, tagDeletePayload, StatusPending, StatusSending)
	if err != nil {
		return err
	}
	skip := make(map[string]bool, len(deleting))
	for _, id := range deleting {
		skip[id] = true
	}
	keep := make(map[string]bool, len(tags))
	for _, t := range tags {
		if skip[t.ID] {
			continue
		}
		keep[t.ID] = true
		if err := upsertTag(ctx, tx, t); err != nil {
			return err
		}
	}
	ids, err := queryStrings(ctx, tx, `SELECT id FROM tags`)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if keep[id] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tags WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpsertTag insère ou met à jour un seul tag (tag tout juste créé sur le
// serveur, avant la passe suivante).
func (m *Mailbox) UpsertTag(ctx context.Context, t Tag) error {
	return upsertTag(ctx, m.sql, t)
}

func upsertTag(ctx context.Context, x execer, t Tag) error {
	_, err := x.ExecContext(ctx, `
INSERT INTO tags(id, name, color, unread, count) VALUES (?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	name  = CASE WHEN `+tagPendingGuard+` THEN tags.name ELSE excluded.name END,
	color = CASE WHEN `+tagPendingGuard+` THEN tags.color ELSE excluded.color END,
	unread = excluded.unread, count = excluded.count`,
		t.ID, t.Name, t.Color, t.Unread, t.Count, t.ID, t.ID)
	return err
}

// QueueTagUpdate enregistre tout de suite le nouveau nom et/ou la nouvelle
// couleur (chiffrés ; nil : inchangé) d'un tag et ajoute leur envoi à la
// file, dans une transaction. Un changement du même genre pas encore envoyé
// est remplacé. Faux si le tag n'existe pas.
func (m *Mailbox) QueueTagUpdate(ctx context.Context, id string, name, color []byte, now int64) (bool, error) {
	tx, err := m.sql.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var one int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM tags WHERE id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, ch := range []struct {
		column  string
		value   []byte
		payload string
	}{{"name", name, tagRenamePayload}, {"color", color, tagColorPayload}} {
		if ch.value == nil {
			continue
		}
		// column ne vient que de la liste ci-dessus, jamais de l'utilisateur.
		if _, err := tx.ExecContext(ctx, `UPDATE tags SET `+ch.column+` = ? WHERE id = ?`, ch.value, id); err != nil {
			return false, err
		}
		if err := queueTagAction(ctx, tx, id, ch.payload, now); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// QueueTagDelete supprime tout de suite un tag de la base et ajoute sa
// suppression à la file ; ses changements pas encore envoyés sont abandonnés.
// Faux si le tag n'existe pas.
func (m *Mailbox) QueueTagDelete(ctx context.Context, id string, now int64) (bool, error) {
	tx, err := m.sql.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM tags WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sync_queue WHERE entity = ? AND entity_id = ? AND status = ?`,
		EntityTag, id, StatusPending); err != nil {
		return false, err
	}
	if err := queueTagAction(ctx, tx, id, tagDeletePayload, now); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// queueTagAction ajoute une action sur un tag, en remplaçant la même action
// pas encore envoyée.
func queueTagAction(ctx context.Context, x execer, id, payload string, now int64) error {
	if _, err := x.ExecContext(ctx, `
DELETE FROM sync_queue WHERE entity = ? AND entity_id = ? AND status = ? AND payload = ?`,
		EntityTag, id, StatusPending, payload); err != nil {
		return err
	}
	_, err := x.ExecContext(ctx, `
INSERT INTO sync_queue(entity, entity_id, payload, status, created_at)
VALUES (?, ?, ?, ?, ?)`, EntityTag, id, payload, StatusPending, now)
	return err
}
