package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// Opérations sur les messages, du même nom que celles de MsgActionRequest,
// et sur les dossiers (FolderActionRequest).
const (
	OpRead   = "read"
	OpUnread = "!read"
	OpFlag   = "flag"
	OpUnflag = "!flag"
	OpMove   = "move"   // vers Action.FolderID
	OpTrash  = "trash"  // vers la corbeille
	OpDelete = "delete" // suppression définitive
	OpColor  = "color"  // dossier, tag : couleur (la valeur est lue dans la base à l'envoi)
	OpRename = "rename" // tag : nom (lu dans tags.name à l'envoi)
)

// ID fixes de la corbeille et du dossier spam.
const (
	TrashFolderID = "3"
	SpamFolderID  = "4"
)

// États d'une action de la file.
const (
	StatusPending = "pending" // à envoyer
	StatusSending = "sending" // envoi en cours
	StatusError   = "error"   // refusée par le serveur, annulée localement
)

// Éléments visés par une action de la file.
const (
	EntityMessage = "message"
	EntityFolder  = "folder"
	EntityTag     = "tag"
)

const entityMessage = EntityMessage

// pendingGuard : vrai si le message ? a une action pas encore confirmée par
// le serveur. La synchronisation en lecture ne doit pas l'écraser.
const pendingGuard = `EXISTS (SELECT 1 FROM sync_queue
	WHERE entity = 'message' AND entity_id = ? AND status IN ('pending', 'sending'))`

// folderPendingGuard : idem pour un dossier ? (sa couleur locale est gardée).
const folderPendingGuard = `EXISTS (SELECT 1 FROM sync_queue
	WHERE entity = 'folder' AND entity_id = ? AND status IN ('pending', 'sending'))`

// Action est une action sur un message ou un dossier (Entity), en attente
// d'envoi au serveur.
type Action struct {
	ID       int64
	Entity   string // EntityMessage, EntityFolder ou EntityTag
	ItemID   string // ID du message, du dossier ou du tag
	Op       string
	FolderID string // dossier cible (move, trash)
	From     string // dossier du message au moment de l'action
	Attempts int
	NextAt   int64 // ms ; pas d'envoi avant
}

// actionPayload : colonne payload de sync_queue (ID et opération seulement,
// rien de sensible).
type actionPayload struct {
	Op     string `json:"op"`
	Folder string `json:"l,omitempty"`
	From   string `json:"from,omitempty"`
}

// ErrUnknownOp : opération non prise en charge.
var ErrUnknownOp = errors.New("opération inconnue")

// QueueMessageAction applique tout de suite une action aux messages ids dans
// la base locale (drapeaux, dossier, compteurs des dossiers) et l'ajoute à la
// file d'envoi, dans une seule transaction. Les messages absents, ou déjà
// dans l'état demandé, sont ignorés. target est le dossier cible de OpMove.
// Renvoie les ID des messages effectivement modifiés.
func (m *Mailbox) QueueMessageAction(ctx context.Context, op string, ids []string, target string, now int64) ([]string, error) {
	switch op {
	case OpRead, OpUnread, OpFlag, OpUnflag, OpDelete:
	case OpTrash:
		target = TrashFolderID
	case OpMove:
		if target == "" {
			return nil, errors.New("dossier cible manquant")
		}
	default:
		return nil, ErrUnknownOp
	}

	tx, err := m.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var changed []string
	for _, id := range ids {
		var folder, flags string
		err := tx.QueryRowContext(ctx, `SELECT folder_id, flags FROM messages WHERE id = ?`, id).Scan(&folder, &flags)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		unread := strings.Contains(flags, "u")

		switch op {
		case OpRead, OpUnread, OpFlag, OpUnflag:
			c, set := byte('u'), op == OpUnread
			if op == OpFlag || op == OpUnflag {
				c, set = 'f', op == OpFlag
			}
			if strings.IndexByte(flags, c) >= 0 == set {
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE messages SET flags = ? WHERE id = ?`,
				setFlag(flags, c, set), id); err != nil {
				return nil, err
			}
			if c == 'u' {
				delta := -1
				if set {
					delta = 1
				}
				if err := addFolderCounts(ctx, tx, folder, 0, delta); err != nil {
					return nil, err
				}
			}
		case OpMove, OpTrash:
			if folder == target {
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE messages SET folder_id = ? WHERE id = ?`, target, id); err != nil {
				return nil, err
			}
			if err := moveFolderCounts(ctx, tx, folder, target, unread); err != nil {
				return nil, err
			}
		case OpDelete:
			if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE id = ?`, id); err != nil {
				return nil, err
			}
			if err := moveFolderCounts(ctx, tx, folder, "", unread); err != nil {
				return nil, err
			}
		}

		payload, err := json.Marshal(actionPayload{Op: op, Folder: target, From: folder})
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO sync_queue(entity, entity_id, payload, status, created_at)
VALUES (?, ?, ?, ?, ?)`, entityMessage, id, string(payload), StatusPending, now); err != nil {
			return nil, err
		}
		changed = append(changed, id)
	}
	return changed, tx.Commit()
}

// QueueFolderColor enregistre tout de suite la couleur d'un dossier ("#RRGGBB",
// "1"…"9" ou "") et ajoute son envoi à la file, dans une transaction. Une couleur
// pas encore envoyée est remplacée (une seule action par dossier). Faux si
// le dossier n'existe pas.
func (m *Mailbox) QueueFolderColor(ctx context.Context, folderID, color string, now int64) (bool, error) {
	tx, err := m.sql.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE folders SET color = ? WHERE id = ?`, color, folderID)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `
DELETE FROM sync_queue WHERE entity = ? AND entity_id = ? AND status = ? AND payload = ?`,
		EntityFolder, folderID, StatusPending, colorPayload); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO sync_queue(entity, entity_id, payload, status, created_at)
VALUES (?, ?, ?, ?, ?)`, EntityFolder, folderID, colorPayload, StatusPending, now); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// colorPayload : payload d'un changement de couleur (la couleur elle-même
// est relue dans folders.color à l'envoi).
const colorPayload = `{"op":"color"}`

// setFlag ajoute (set) ou retire le drapeau c de flags.
func setFlag(flags string, c byte, set bool) string {
	flags = strings.ReplaceAll(flags, string(c), "")
	if set {
		flags += string(c)
	}
	return flags
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// addFolderCounts ajuste les compteurs affichés d'un dossier (la passe de
// synchronisation suivante les remplace par ceux du serveur).
func addFolderCounts(ctx context.Context, x execer, folder string, count, unread int) error {
	_, err := x.ExecContext(ctx, `
UPDATE folders SET count = MAX(count + ?, 0), unread = MAX(unread + ?, 0) WHERE id = ?`,
		count, unread, folder)
	return err
}

// moveFolderCounts : un message quitte from pour to ("" : supprimé).
func moveFolderCounts(ctx context.Context, x execer, from, to string, unread bool) error {
	u := 0
	if unread {
		u = 1
	}
	if err := addFolderCounts(ctx, x, from, -1, -u); err != nil {
		return err
	}
	if to == "" {
		return nil
	}
	return addFolderCounts(ctx, x, to, 1, u)
}

// PendingActions renvoie, dans l'ordre où elles ont été faites, au plus
// limit actions à envoyer (y compris celles dont next_at n'est pas atteint :
// l'appelant doit les sauter, ainsi que les suivantes du même message).
func (m *Mailbox) PendingActions(ctx context.Context, limit int) ([]Action, error) {
	rows, err := m.sql.QueryContext(ctx, `
SELECT id, entity, entity_id, payload, attempts, next_at FROM sync_queue
WHERE entity IN (?, ?, ?, ?) AND status = ? ORDER BY id LIMIT ?`,
		EntityMessage, EntityFolder, EntityTag, EntityOutgoing, StatusPending, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Action
	for rows.Next() {
		var a Action
		var payload string
		if err := rows.Scan(&a.ID, &a.Entity, &a.ItemID, &payload, &a.Attempts, &a.NextAt); err != nil {
			return nil, err
		}
		var p actionPayload
		if err := json.Unmarshal([]byte(payload), &p); err != nil {
			return nil, err
		}
		a.Op, a.FolderID, a.From = p.Op, p.Folder, p.From
		out = append(out, a)
	}
	return out, rows.Err()
}

// CountPendingActions renvoie le nombre d'actions pas encore envoyées.
func (m *Mailbox) CountPendingActions(ctx context.Context) (int, error) {
	var n int
	err := m.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM sync_queue WHERE status IN (?, ?)`,
		StatusPending, StatusSending).Scan(&n)
	return n, err
}

// SetActionSending marque une action en cours d'envoi.
func (m *Mailbox) SetActionSending(ctx context.Context, id int64) error {
	_, err := m.sql.ExecContext(ctx, `UPDATE sync_queue SET status = ? WHERE id = ?`, StatusSending, id)
	return err
}

// DeleteAction retire une action envoyée avec succès.
func (m *Mailbox) DeleteAction(ctx context.Context, id int64) error {
	_, err := m.sql.ExecContext(ctx, `DELETE FROM sync_queue WHERE id = ?`, id)
	return err
}

// RetryAction remet une action en attente, à réessayer à partir de nextAt (ms).
func (m *Mailbox) RetryAction(ctx context.Context, id int64, attempts int, nextAt int64, cause string) error {
	_, err := m.sql.ExecContext(ctx, `
UPDATE sync_queue SET status = ?, attempts = ?, next_at = ?, error = ? WHERE id = ?`,
		StatusPending, attempts, nextAt, cause, id)
	return err
}

// FailAction marque une action refusée définitivement par le serveur et
// remet à zéro la synchronisation des dossiers concernés : la passe suivante
// les relit entièrement, ce qui rétablit l'état du serveur dans la base.
func (m *Mailbox) FailAction(ctx context.Context, id int64, cause string, folders ...string) error {
	tx, err := m.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE sync_queue SET status = ?, error = ? WHERE id = ?`,
		StatusError, cause, id); err != nil {
		return err
	}
	for _, f := range folders {
		if f == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE folders SET synced_modseq = 0 WHERE id = ?`, f); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ResetSending remet en attente les actions restées « en cours d'envoi »
// (appli arrêtée pendant l'envoi). Les opérations sont idempotentes : les
// renvoyer est sans risque.
func (m *Mailbox) ResetSending(ctx context.Context) error {
	_, err := m.sql.ExecContext(ctx, `UPDATE sync_queue SET status = ? WHERE status = ?`,
		StatusPending, StatusSending)
	return err
}
