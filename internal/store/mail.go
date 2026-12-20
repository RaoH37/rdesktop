package store

import (
	"context"
	"database/sql"
	"strings"
)

// Folder est une ligne de la table folders.
type Folder struct {
	ID           string
	ParentID     string
	Name         string
	Color        string // "#RRGGBB", "1"…"9" (palette) ou "" (aucune)
	View         string
	Flags        string
	Unread       int
	Count        int
	ServerModSeq int
	SyncedModSeq int
	SyncedAt     int64 // ms ; 0 : jamais synchronisé
}

// Message est une ligne de la table messages. Date est en millisecondes
// depuis l'epoch. Sender et Recipients sont du JSON (voir le schéma).
// BodyRev vaut -1 quand le .eml n'est pas téléchargé.
type Message struct {
	ID         string
	FolderID   string
	Date       int64
	Size       int64
	Flags      string
	Tags       string
	ModSeq     int
	Rev        int
	Subject    string
	Sender     string
	Recipients string
	Fragment   string
	BodyRev    int
	Cc         *string // Cc lus dans le .eml (liste JSON), nil s'il n'a pas été lu ; jamais écrit par UpsertMessages
}

// HasBody indique si le .eml de la révision courante est stocké.
func (m Message) HasBody() bool { return m.BodyRev >= 0 && m.BodyRev == m.Rev }

// MessageRef identifie un message et sa révision.
type MessageRef struct {
	ID  string
	Rev int
}

// ListFolders renvoie tous les dossiers.
func (m *Mailbox) ListFolders(ctx context.Context) ([]Folder, error) {
	return m.queryFolders(ctx, `ORDER BY id`)
}

// GetFolder renvoie un dossier, ErrNotFound s'il n'existe pas.
func (m *Mailbox) GetFolder(ctx context.Context, id string) (Folder, error) {
	fs, err := m.queryFolders(ctx, `WHERE id = ?`, id)
	if err != nil {
		return Folder{}, err
	}
	if len(fs) == 0 {
		return Folder{}, ErrNotFound
	}
	return fs[0], nil
}

// queryFolders : dossiers, avec la fin de requête where (paramétrée).
func (m *Mailbox) queryFolders(ctx context.Context, where string, args ...any) ([]Folder, error) {
	rows, err := m.sql.QueryContext(ctx, `
SELECT id, parent_id, name, color, view, flags, unread, count, server_modseq, synced_modseq, synced_at
FROM folders `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Folder
	for rows.Next() {
		var f Folder
		if err := rows.Scan(&f.ID, &f.ParentID, &f.Name, &f.Color, &f.View, &f.Flags,
			&f.Unread, &f.Count, &f.ServerModSeq, &f.SyncedModSeq, &f.SyncedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ReplaceFolders enregistre la liste complète des dossiers du serveur :
// insère ou met à jour chacun (sans toucher à synced_modseq), puis supprime
// les dossiers absents de la liste avec leurs messages. Renvoie les ID des
// messages supprimés, pour effacer leurs fichiers.
func (m *Mailbox) ReplaceFolders(ctx context.Context, folders []Folder) (removed []string, err error) {
	tx, err := m.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	keep := make(map[string]bool, len(folders))
	for _, f := range folders {
		keep[f.ID] = true
		if err := upsertFolder(ctx, tx, f); err != nil {
			return nil, err
		}
	}

	ids, err := queryStrings(ctx, tx, `SELECT id FROM folders`)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if keep[id] {
			continue
		}
		msgs, err := queryStrings(ctx, tx, `SELECT id FROM messages WHERE folder_id = ?`, id)
		if err != nil {
			return nil, err
		}
		removed = append(removed, msgs...)
		if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE folder_id = ?`, id); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM folders WHERE id = ?`, id); err != nil {
			return nil, err
		}
	}
	return removed, tx.Commit()
}

// UpsertFolder insère ou met à jour un seul dossier (dossier tout juste
// créé sur le serveur, avant la passe suivante qui le complétera).
func (m *Mailbox) UpsertFolder(ctx context.Context, f Folder) error {
	return upsertFolder(ctx, m.sql, f)
}

// upsertFolder : insère ou met à jour un dossier, sans toucher à
// synced_modseq ni à synced_at, ni à sa couleur si un changement de couleur
// attend d'être envoyé.
func upsertFolder(ctx context.Context, x execer, f Folder) error {
	_, err := x.ExecContext(ctx, `
INSERT INTO folders(id, parent_id, name, color, view, flags, unread, count, server_modseq)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	parent_id = excluded.parent_id, name = excluded.name, view = excluded.view,
	color = CASE WHEN `+folderPendingGuard+` THEN folders.color ELSE excluded.color END,
	flags = excluded.flags, unread = excluded.unread, count = excluded.count,
	server_modseq = excluded.server_modseq`,
		f.ID, f.ParentID, f.Name, f.Color, f.View, f.Flags, f.Unread, f.Count, f.ServerModSeq, f.ID)
	return err
}

// MarkFoldersChecked enregistre at (ms) comme dernière synchronisation des
// dossiers à jour (synced_modseq = server_modseq), en fin de passe réussie.
func (m *Mailbox) MarkFoldersChecked(ctx context.Context, at int64) error {
	_, err := m.sql.ExecContext(ctx, `UPDATE folders SET synced_at = ? WHERE synced_modseq = server_modseq`, at)
	return err
}

// SetFolderSynced enregistre jusqu'où les messages d'un dossier sont à jour.
func (m *Mailbox) SetFolderSynced(ctx context.Context, id string, modseq int) error {
	_, err := m.sql.ExecContext(ctx, `UPDATE folders SET synced_modseq = ? WHERE id = ?`, modseq, id)
	return err
}

// UpsertMessages insère ou met à jour des en-têtes venus du serveur. body_rev
// est conservé : le contenu stocké reste valable tant que la révision ne
// change pas. Un message qui a une action locale pas encore confirmée par le
// serveur (sync_queue) n'est ni recréé ni modifié : l'action locale prime
// jusqu'à son envoi.
func (m *Mailbox) UpsertMessages(ctx context.Context, msgs []Message) error {
	if len(msgs) == 0 {
		return nil
	}
	tx, err := m.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO messages(id, folder_id, date, size, flags, tags, modseq, rev, subject, sender, recipients, fragment)
SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
WHERE NOT `+pendingGuard+`
ON CONFLICT(id) DO UPDATE SET
	folder_id = excluded.folder_id, date = excluded.date, size = excluded.size,
	flags = excluded.flags, tags = excluded.tags, modseq = excluded.modseq, rev = excluded.rev,
	subject = excluded.subject, sender = excluded.sender,
	recipients = excluded.recipients, fragment = excluded.fragment,
	cc = CASE WHEN excluded.rev = messages.rev THEN messages.cc ELSE NULL END`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, x := range msgs {
		if _, err := stmt.ExecContext(ctx, x.ID, x.FolderID, x.Date, x.Size, x.Flags, x.Tags,
			x.ModSeq, x.Rev, x.Subject, x.Sender, x.Recipients, x.Fragment, x.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// FolderMessageIDs renvoie les ID des messages d'un dossier.
func (m *Mailbox) FolderMessageIDs(ctx context.Context, folderID string) ([]string, error) {
	return queryStrings(ctx, m.sql, `SELECT id FROM messages WHERE folder_id = ?`, folderID)
}

// CountMessages renvoie le nombre de messages d'un dossier.
func (m *Mailbox) CountMessages(ctx context.Context, folderID string) (int, error) {
	var n int
	err := m.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE folder_id = ?`, folderID).Scan(&n)
	return n, err
}

// DeleteMessages supprime des messages absents du serveur, sauf ceux qui ont
// une action locale pas encore envoyée (ex. déplacé localement vers un
// dossier où le serveur ne l'a pas encore). Renvoie les ID supprimés.
func (m *Mailbox) DeleteMessages(ctx context.Context, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	tx, err := m.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var deleted []string
	for _, id := range ids {
		res, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE id = ? AND NOT `+pendingGuard, id, id)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			deleted = append(deleted, id)
		}
	}
	return deleted, tx.Commit()
}

const messageColumns = `id, folder_id, date, size, flags, tags, modseq, rev,
	subject, sender, recipients, fragment, COALESCE(body_rev, -1), cc`

func scanMessage(rows *sql.Rows) (Message, error) {
	var x Message
	err := rows.Scan(&x.ID, &x.FolderID, &x.Date, &x.Size, &x.Flags, &x.Tags, &x.ModSeq, &x.Rev,
		&x.Subject, &x.Sender, &x.Recipients, &x.Fragment, &x.BodyRev, &x.Cc)
	return x, err
}

// ListMessages renvoie les messages d'un dossier, du plus récent au plus ancien.
func (m *Mailbox) ListMessages(ctx context.Context, folderID string) ([]Message, error) {
	return m.queryMessages(ctx, `WHERE folder_id = ? ORDER BY date DESC, id`, folderID)
}

// ListTaggedMessages renvoie les messages qui portent le tag tagID (colonne
// tags : ID séparés par des virgules), hors des dossiers exclude, du plus
// récent au plus ancien.
func (m *Mailbox) ListTaggedMessages(ctx context.Context, tagID string, exclude ...string) ([]Message, error) {
	where := `WHERE tags != '' AND (',' || tags || ',') LIKE ? ESCAPE '\'`
	args := []any{"%," + escapeLike(tagID) + ",%"}
	if len(exclude) > 0 {
		where += ` AND folder_id NOT IN (?` + strings.Repeat(`, ?`, len(exclude)-1) + `)`
		for _, f := range exclude {
			args = append(args, f)
		}
	}
	return m.queryMessages(ctx, where+` ORDER BY date DESC, id`, args...)
}

// escapeLike protège les caractères spéciaux de LIKE (ESCAPE '\').
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// queryMessages : messages, avec la fin de requête where (paramétrée).
func (m *Mailbox) queryMessages(ctx context.Context, where string, args ...any) ([]Message, error) {
	rows, err := m.sql.QueryContext(ctx, `SELECT `+messageColumns+` FROM messages `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		x, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// GetMessage renvoie un message, ErrNotFound s'il n'existe pas.
func (m *Mailbox) GetMessage(ctx context.Context, id string) (Message, error) {
	rows, err := m.sql.QueryContext(ctx, `SELECT `+messageColumns+` FROM messages WHERE id = ?`, id)
	if err != nil {
		return Message{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return Message{}, err
		}
		return Message{}, ErrNotFound
	}
	return scanMessage(rows)
}

// MessagesWithoutBody renvoie, du plus récent au plus ancien, les messages
// reçus depuis since (ms) dont le .eml de la révision courante manque.
func (m *Mailbox) MessagesWithoutBody(ctx context.Context, since int64, limit int) ([]MessageRef, error) {
	rows, err := m.sql.QueryContext(ctx, `
SELECT id, rev FROM messages
WHERE date >= ? AND (body_rev IS NULL OR body_rev <> rev)
ORDER BY date DESC LIMIT ?`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MessageRef
	for rows.Next() {
		var r MessageRef
		if err := rows.Scan(&r.ID, &r.Rev); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetBodyRev enregistre la révision du .eml stocké (-1 : plus de fichier).
func (m *Mailbox) SetBodyRev(ctx context.Context, id string, rev int) error {
	var v any = rev
	if rev < 0 {
		v = nil
	}
	_, err := m.sql.ExecContext(ctx, `UPDATE messages SET body_rev = ? WHERE id = ?`, v, id)
	return err
}

// MessagesWithoutCc renvoie les messages dont le .eml de la révision courante
// est stocké mais pas encore lu pour ses Cc (voir SetCc).
func (m *Mailbox) MessagesWithoutCc(ctx context.Context, limit int) ([]MessageRef, error) {
	rows, err := m.sql.QueryContext(ctx, `
SELECT id, rev FROM messages WHERE cc IS NULL AND body_rev = rev ORDER BY date DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MessageRef
	for rows.Next() {
		var r MessageRef
		if err := rows.Scan(&r.ID, &r.Rev); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetCc enregistre les Cc (liste JSON) lus dans le .eml de la révision rev ;
// sans effet si le message a changé de révision entre-temps.
func (m *Mailbox) SetCc(ctx context.Context, id string, rev int, cc string) error {
	_, err := m.sql.ExecContext(ctx, `UPDATE messages SET cc = ? WHERE id = ? AND rev = ?`, cc, id, rev)
	return err
}

// MessageQuery : recherche de messages (SearchMessages). Les champs vides ne
// filtrent rien.
type MessageQuery struct {
	// Match : expression FTS5 sur l'index plein texte (colonnes subject,
	// sender, recipients, fragment), voir sync.Criteria.
	Match          string
	InFolders      []string // dans ces dossiers seulement (nil : tous)
	ExceptFolders  []string // hors de ces dossiers
	TagID          string
	After, Before  int64 // ms ; date ≥ After, date < Before (0 : sans limite)
	Unread         bool
	Flagged        bool
	WithAttachment bool
}

// SearchMessages renvoie, du plus récent au plus ancien, les messages qui
// remplissent q.
func (m *Mailbox) SearchMessages(ctx context.Context, q MessageQuery) ([]Message, error) {
	var where []string
	var args []any
	in := func(col string, not bool, ids []string) {
		op := " IN ("
		if not {
			op = " NOT IN ("
		}
		where = append(where, col+op+strings.TrimSuffix(strings.Repeat("?, ", len(ids)), ", ")+")")
		for _, id := range ids {
			args = append(args, id)
		}
	}
	if q.Match != "" {
		where = append(where, `num IN (SELECT rowid FROM messages_fts WHERE messages_fts MATCH ?)`)
		args = append(args, q.Match)
	}
	if q.InFolders != nil {
		if len(q.InFolders) == 0 {
			return nil, nil
		}
		in("folder_id", false, q.InFolders)
	}
	if len(q.ExceptFolders) > 0 {
		in("folder_id", true, q.ExceptFolders)
	}
	if q.TagID != "" {
		where = append(where, `(',' || tags || ',') LIKE ? ESCAPE '\'`)
		args = append(args, "%,"+escapeLike(q.TagID)+",%")
	}
	if q.After > 0 {
		where, args = append(where, `date >= ?`), append(args, q.After)
	}
	if q.Before > 0 {
		where, args = append(where, `date < ?`), append(args, q.Before)
	}
	for _, f := range []struct {
		on   bool
		flag string
	}{{q.Unread, "u"}, {q.Flagged, "f"}, {q.WithAttachment, "a"}} {
		if f.on {
			where, args = append(where, `instr(flags, ?) > 0`), append(args, f.flag)
		}
	}
	clause := ""
	if len(where) > 0 {
		clause = "WHERE " + strings.Join(where, " AND ")
	}
	return m.queryMessages(ctx, clause+` ORDER BY date DESC, id`, args...)
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func queryStrings(ctx context.Context, q querier, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
