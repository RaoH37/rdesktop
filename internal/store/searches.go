package store

import "context"

// SavedSearch : recherche enregistrée ; Criteria : JSON (sync.Criteria).
type SavedSearch struct {
	ID       string
	Name     string
	Criteria string
	Created  int64 // ms
}

// ListSavedSearches renvoie les recherches enregistrées, de la plus ancienne
// à la plus récente.
func (m *Mailbox) ListSavedSearches(ctx context.Context) ([]SavedSearch, error) {
	rows, err := m.sql.QueryContext(ctx, `SELECT id, name, criteria, created FROM saved_searches ORDER BY created, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SavedSearch
	for rows.Next() {
		var s SavedSearch
		if err := rows.Scan(&s.ID, &s.Name, &s.Criteria, &s.Created); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// PutSavedSearch crée la recherche, ou remplace nom et critères d'une
// recherche existante (created inchangé).
func (m *Mailbox) PutSavedSearch(ctx context.Context, s SavedSearch) error {
	_, err := m.sql.ExecContext(ctx, `
INSERT INTO saved_searches(id, name, criteria, created) VALUES (?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET name = excluded.name, criteria = excluded.criteria`,
		s.ID, s.Name, s.Criteria, s.Created)
	return err
}

// DeleteSavedSearch supprime une recherche enregistrée (absente : rien à faire).
func (m *Mailbox) DeleteSavedSearch(ctx context.Context, id string) error {
	_, err := m.sql.ExecContext(ctx, `DELETE FROM saved_searches WHERE id = ?`, id)
	return err
}
