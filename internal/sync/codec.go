package sync

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/store"
)

// Address est une adresse email avec son nom affiché.
type Address = carbonio.Address

// Folder est un dossier, prêt à afficher.
type Folder struct {
	ID       string
	ParentID string
	Name     string
	// Color : couleur choisie dans Carbonio, "#RRGGBB" (personnalisée) ou
	// index de la palette "1"…"9" ; "" : aucune.
	Color    string
	Unread   int
	Count    int
	SyncedAt time.Time // dernière synchronisation ; zéro : jamais
}

// Tag est un tag, prêt à afficher.
type Tag struct {
	ID     string
	Name   string
	Color  string // comme Folder.Color
	Unread int
	Count  int
}

// Header est l'en-tête d'un message, prêt à afficher.
type Header struct {
	ID       string
	FolderID string
	Date     time.Time
	Size     int64
	Flags    string
	From     Address
	To       []Address
	Cc       []Address
	Subject  string
	Fragment string
	HasBody  bool     // .eml disponible hors ligne
	Tags     []string // ID des tags du message, dans l'ordre du serveur
}

// Unread, Flagged, HasAttachment, Replied, Draft, Forwarded, Urgent,
// LowPriority : lecture des drapeaux Carbonio (champ f de Zimbra).
func (h Header) Unread() bool        { return strings.Contains(h.Flags, "u") }
func (h Header) Flagged() bool       { return strings.Contains(h.Flags, "f") }
func (h Header) HasAttachment() bool { return strings.Contains(h.Flags, "a") }
func (h Header) Replied() bool       { return strings.Contains(h.Flags, "r") }
func (h Header) Draft() bool         { return strings.Contains(h.Flags, "d") }
func (h Header) Forwarded() bool     { return strings.Contains(h.Flags, "w") }
func (h Header) Urgent() bool        { return strings.Contains(h.Flags, "!") }
func (h Header) LowPriority() bool   { return strings.Contains(h.Flags, "?") }

// recipients est la forme sérialisée (JSON, colonne messages.recipients)
// des destinataires.
type recipients struct {
	To []Address `json:"to,omitempty"`
	Cc []Address `json:"cc,omitempty"`
}

// emlAAD lie un .eml chiffré à son message : un fichier recopié sous le nom
// d'un autre message ne se déchiffre pas.
func emlAAD(id string) []byte { return []byte("eml:" + id) }

func folderRow(f carbonio.Folder) store.Folder {
	return store.Folder{
		ID: f.ID, ParentID: f.ParentID, Name: f.Name, Color: folderColor(f),
		View: f.View, Flags: f.Flags, Unread: f.Unread, Count: f.Count, ServerModSeq: f.ModSeq,
	}
}

// QueueFolderColor change tout de suite la couleur d'un dossier dans la base
// et ajoute son envoi au serveur à la file. color : "#RRGGBB", "1"…"9"
// (palette) ou "" (aucune). Faux si le dossier n'existe pas.
func QueueFolderColor(ctx context.Context, mb *store.Mailbox, folderID, color string, now time.Time) (bool, error) {
	return mb.QueueFolderColor(ctx, folderID, color, now.UnixMilli())
}

// localFolderColor : couleur locale d'un dossier (à envoyer au serveur).
func localFolderColor(ctx context.Context, mb *store.Mailbox, folderID string) (string, error) {
	f, err := mb.GetFolder(ctx, folderID)
	if err != nil {
		return "", err
	}
	return f.Color, nil
}

func folderColor(f carbonio.Folder) string { return colorString(f.Color, f.RGB) }

// colorString : rgb si la couleur est personnalisée, sinon l'index n de la
// palette, "" sans couleur.
func colorString(n int, rgb string) string {
	switch {
	case rgb != "":
		return rgb
	case n > 0:
		return strconv.Itoa(n)
	}
	return ""
}

func tagRow(t carbonio.Tag) store.Tag {
	return store.Tag{ID: t.ID, Name: t.Name, Color: colorString(t.Color, t.RGB), Unread: t.Unread, Count: t.Count}
}

func toTag(t store.Tag) Tag {
	return Tag{ID: t.ID, Name: t.Name, Color: t.Color, Unread: t.Unread, Count: t.Count}
}

// LoadTags lit les tags de la base locale.
func LoadTags(ctx context.Context, mb *store.Mailbox) ([]Tag, error) {
	rows, err := mb.ListTags(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Tag, 0, len(rows))
	for _, r := range rows {
		out = append(out, toTag(r))
	}
	return out, nil
}

// localTag : tag de la base (nom et couleur à envoyer).
func localTag(ctx context.Context, mb *store.Mailbox, id string) (Tag, error) {
	r, err := mb.GetTag(ctx, id)
	if err != nil {
		return Tag{}, err
	}
	return toTag(r), nil
}

// QueueTagUpdate change tout de suite le nom et/ou la couleur d'un tag dans
// la base (nil : inchangé) et ajoute leur envoi à la file. Faux si le tag
// n'existe pas.
func QueueTagUpdate(ctx context.Context, mb *store.Mailbox, id string, name, color *string, now time.Time) (bool, error) {
	return mb.QueueTagUpdate(ctx, id, name, color, now.UnixMilli())
}

// QueueTagDelete supprime tout de suite un tag de la base et ajoute sa
// suppression à la file. Faux si le tag n'existe pas.
func QueueTagDelete(ctx context.Context, mb *store.Mailbox, id string, now time.Time) (bool, error) {
	return mb.QueueTagDelete(ctx, id, now.UnixMilli())
}

func messageRow(m carbonio.Message) (store.Message, error) {
	from, err := json.Marshal(m.From)
	if err != nil {
		return store.Message{}, err
	}
	rcpt, err := json.Marshal(recipients{To: m.To, Cc: m.Cc})
	if err != nil {
		return store.Message{}, err
	}
	return store.Message{
		ID: m.ID, FolderID: m.FolderID, Date: m.Date.UnixMilli(), Size: m.Size,
		Flags: m.Flags, Tags: m.Tags, ModSeq: m.ModSeq, Rev: m.Rev,
		Subject: m.Subject, Sender: string(from), Recipients: string(rcpt), Fragment: m.Fragment,
	}, nil
}

func toHeader(m store.Message) (Header, error) {
	h := Header{ID: m.ID, FolderID: m.FolderID, Date: time.UnixMilli(m.Date), Size: m.Size,
		Flags: m.Flags, HasBody: m.HasBody(), Subject: m.Subject, Fragment: m.Fragment}
	if m.Tags != "" {
		h.Tags = strings.Split(m.Tags, ",")
	}
	if err := json.Unmarshal([]byte(m.Sender), &h.From); err != nil {
		return h, fmt.Errorf("message %s, expéditeur: %w", m.ID, err)
	}
	var r recipients
	if err := json.Unmarshal([]byte(m.Recipients), &r); err != nil {
		return h, fmt.Errorf("message %s, destinataires: %w", m.ID, err)
	}
	h.To, h.Cc = r.To, r.Cc
	if len(h.Cc) == 0 && m.Cc != nil && *m.Cc != "" {
		// Carbonio ne donne pas Cc dans une recherche : lus dans le .eml.
		if err := json.Unmarshal([]byte(*m.Cc), &h.Cc); err != nil {
			return h, fmt.Errorf("message %s, copie: %w", m.ID, err)
		}
	}
	return h, nil
}

// ccColumn : Cc lus dans le .eml, sous forme de colonne messages.cc (liste
// JSON ; "" : lu, sans Cc).
func ccColumn(cc []Address) (string, error) {
	if len(cc) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(cc)
	return string(raw), err
}

// LoadFolders lit les dossiers de la base locale.
func LoadFolders(ctx context.Context, mb *store.Mailbox) ([]Folder, error) {
	rows, err := mb.ListFolders(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Folder, 0, len(rows))
	for _, f := range rows {
		var synced time.Time
		if f.SyncedAt > 0 {
			synced = time.UnixMilli(f.SyncedAt)
		}
		out = append(out, Folder{ID: f.ID, ParentID: f.ParentID, Name: f.Name, Color: f.Color,
			Unread: f.Unread, Count: f.Count, SyncedAt: synced})
	}
	return out, nil
}

// LoadHeaders lit les en-têtes d'un dossier, du plus récent au plus ancien.
func LoadHeaders(ctx context.Context, mb *store.Mailbox, folderID string) ([]Header, error) {
	rows, err := mb.ListMessages(ctx, folderID)
	if err != nil {
		return nil, err
	}
	return toHeaders(ctx, rows)
}

// LoadTagHeaders lit les en-têtes des messages qui portent le tag tagID,
// tous dossiers confondus sauf la corbeille et le spam (comme la recherche
// de Carbonio par défaut), du plus récent au plus ancien.
func LoadTagHeaders(ctx context.Context, mb *store.Mailbox, tagID string) ([]Header, error) {
	rows, err := mb.ListTaggedMessages(ctx, tagID, store.TrashFolderID, store.SpamFolderID)
	if err != nil {
		return nil, err
	}
	return toHeaders(ctx, rows)
}

func toHeaders(ctx context.Context, rows []store.Message) ([]Header, error) {
	out := make([]Header, 0, len(rows))
	for _, m := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := toHeader(m)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}
