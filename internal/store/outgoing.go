package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
)

// Boîte d'envoi : messages rédigés, en attente d'envoi par la synchronisation.
const (
	EntityOutgoing = "outgoing" // entité de sync_queue : entity_id = outgoing.num
	OpSend         = "send"
)

// Outgoing est un message de la boîte d'envoi. Draft est le JSON de
// sync.Draft ; Status et Error viennent de son action dans sync_queue
// (StatusError : refusé par le serveur, à corriger par l'utilisateur).
type Outgoing struct {
	Num     int64
	Draft   string
	Created int64 // ms
	Status  string
	Error   string // code de faute, sans donnée personnelle
}

// QueueOutgoing ajoute un message à la boîte d'envoi et son envoi à la file,
// dans une seule transaction. replace > 0 : message de la boîte d'envoi qu'il
// remplace (refusé puis corrigé), retiré avec son action.
func (m *Mailbox) QueueOutgoing(ctx context.Context, draft string, replace, now int64) (int64, error) {
	tx, err := m.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if replace > 0 {
		if err := deleteOutgoing(ctx, tx, replace); err != nil {
			return 0, err
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO outgoing(draft, created) VALUES (?, ?)`, draft, now)
	if err != nil {
		return 0, err
	}
	num, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO sync_queue(entity, entity_id, payload, status, created_at)
VALUES (?, ?, ?, ?, ?)`, EntityOutgoing, strconv.FormatInt(num, 10), `{"op":"send"}`, StatusPending, now); err != nil {
		return 0, err
	}
	return num, tx.Commit()
}

// GetOutgoing renvoie un message de la boîte d'envoi ; ErrNotFound s'il n'y
// est plus (déjà envoyé, ou abandonné).
func (m *Mailbox) GetOutgoing(ctx context.Context, num int64) (Outgoing, error) {
	o := Outgoing{Num: num}
	err := m.sql.QueryRowContext(ctx, `SELECT draft, created FROM outgoing WHERE num = ?`, num).
		Scan(&o.Draft, &o.Created)
	if errors.Is(err, sql.ErrNoRows) {
		return o, ErrNotFound
	}
	return o, err
}

// ListOutgoing renvoie la boîte d'envoi, du plus ancien au plus récent, avec
// l'état de l'envoi de chaque message.
func (m *Mailbox) ListOutgoing(ctx context.Context) ([]Outgoing, error) {
	rows, err := m.sql.QueryContext(ctx, `
SELECT o.num, o.draft, o.created, COALESCE(q.status, ''), COALESCE(q.error, '')
FROM outgoing o
LEFT JOIN sync_queue q ON q.entity = ? AND q.entity_id = CAST(o.num AS TEXT)
ORDER BY o.num`, EntityOutgoing)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Outgoing
	for rows.Next() {
		var o Outgoing
		if err := rows.Scan(&o.Num, &o.Draft, &o.Created, &o.Status, &o.Error); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// DeleteOutgoing retire un message de la boîte d'envoi et son action (envoyé,
// ou abandonné par l'utilisateur). Les fichiers des pièces jointes sont à
// effacer par l'appelant.
func (m *Mailbox) DeleteOutgoing(ctx context.Context, num int64) error {
	tx, err := m.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := deleteOutgoing(ctx, tx, num); err != nil {
		return err
	}
	return tx.Commit()
}

func deleteOutgoing(ctx context.Context, x execer, num int64) error {
	if _, err := x.ExecContext(ctx, `DELETE FROM outgoing WHERE num = ?`, num); err != nil {
		return err
	}
	_, err := x.ExecContext(ctx, `DELETE FROM sync_queue WHERE entity = ? AND entity_id = ?`,
		EntityOutgoing, strconv.FormatInt(num, 10))
	return err
}
