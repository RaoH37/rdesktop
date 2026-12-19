package store

import "context"

// Tag est une ligne de la table tags. Name et Color sont chiffrés.
type Tag struct {
	ID     string
	Name   []byte
	Color  []byte
	Unread int
	Count  int
}

// ListTags renvoie tous les tags.
func (m *Mailbox) ListTags(ctx context.Context) ([]Tag, error) {
	rows, err := m.sql.QueryContext(ctx, `SELECT id, name, color, unread, count FROM tags ORDER BY id`)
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
// met à jour chacun, puis supprime ceux qui n'y sont plus.
func (m *Mailbox) ReplaceTags(ctx context.Context, tags []Tag) error {
	tx, err := m.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	keep := make(map[string]bool, len(tags))
	for _, t := range tags {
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
	name = excluded.name, color = excluded.color,
	unread = excluded.unread, count = excluded.count`,
		t.ID, t.Name, t.Color, t.Unread, t.Count)
	return err
}
