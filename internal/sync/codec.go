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
	"github.com/RaoH37/rdesktop/internal/vault"
)

// Address est une adresse email avec son nom affiché.
type Address = carbonio.Address

// Folder est un dossier déchiffré, prêt à afficher.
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

// Tag est un tag déchiffré, prêt à afficher.
type Tag struct {
	ID     string
	Name   string
	Color  string // comme Folder.Color
	Unread int
	Count  int
}

// Header est l'en-tête déchiffré d'un message, prêt à afficher.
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

// recipients est la forme sérialisée (puis chiffrée) des destinataires.
type recipients struct {
	To []Address `json:"to,omitempty"`
	Cc []Address `json:"cc,omitempty"`
}

// Chaque valeur chiffrée a un aad qui l'identifie : une valeur recopiée
// ailleurs dans la base ne se déchiffre pas.
func folderAAD(id string) string         { return "folder:" + id + ":name" }
func folderColorAAD(id string) string    { return "folder:" + id + ":color" }
func tagAAD(id, field string) string     { return "tag:" + id + ":" + field }
func messageAAD(id, field string) string { return "message:" + id + ":" + field }
func emlAAD(id string) []byte            { return []byte("eml:" + id) }

func sealFolder(v *vault.Vault, f carbonio.Folder) store.Folder {
	return store.Folder{
		ID: f.ID, ParentID: f.ParentID, Name: v.SealString(f.Name, folderAAD(f.ID)),
		Color: v.SealString(folderColor(f), folderColorAAD(f.ID)),
		View:  f.View, Flags: f.Flags, Unread: f.Unread, Count: f.Count, ServerModSeq: f.ModSeq,
	}
}

// QueueFolderColor change tout de suite la couleur d'un dossier dans la base
// (chiffrée) et ajoute son envoi au serveur à la file. color : "#RRGGBB",
// "1"…"9" (palette) ou "" (aucune). Faux si le dossier n'existe pas.
func QueueFolderColor(ctx context.Context, mb *store.Mailbox, v *vault.Vault, folderID, color string, now time.Time) (bool, error) {
	return mb.QueueFolderColor(ctx, folderID, v.SealString(color, folderColorAAD(folderID)), now.UnixMilli())
}

// localFolderColor : couleur locale d'un dossier (à envoyer au serveur).
func localFolderColor(ctx context.Context, mb *store.Mailbox, v *vault.Vault, folderID string) (string, error) {
	f, err := mb.GetFolder(ctx, folderID)
	if err != nil {
		return "", err
	}
	if f.Color == nil {
		return "", nil
	}
	return v.OpenString(f.Color, folderColorAAD(folderID))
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

func sealTag(v *vault.Vault, t carbonio.Tag) store.Tag {
	return store.Tag{
		ID: t.ID, Name: v.SealString(t.Name, tagAAD(t.ID, "name")),
		Color:  v.SealString(colorString(t.Color, t.RGB), tagAAD(t.ID, "color")),
		Unread: t.Unread, Count: t.Count,
	}
}

func openTag(v *vault.Vault, t store.Tag) (Tag, error) {
	name, err := v.OpenString(t.Name, tagAAD(t.ID, "name"))
	if err != nil {
		return Tag{}, fmt.Errorf("tag %s: %w", t.ID, err)
	}
	color, err := v.OpenString(t.Color, tagAAD(t.ID, "color"))
	if err != nil {
		return Tag{}, fmt.Errorf("tag %s: %w", t.ID, err)
	}
	return Tag{ID: t.ID, Name: name, Color: color, Unread: t.Unread, Count: t.Count}, nil
}

// LoadTags lit et déchiffre les tags de la base locale.
func LoadTags(ctx context.Context, mb *store.Mailbox, v *vault.Vault) ([]Tag, error) {
	rows, err := mb.ListTags(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Tag, 0, len(rows))
	for _, r := range rows {
		t, err := openTag(v, r)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

// localTag : tag de la base, déchiffré (nom et couleur à envoyer).
func localTag(ctx context.Context, mb *store.Mailbox, v *vault.Vault, id string) (Tag, error) {
	r, err := mb.GetTag(ctx, id)
	if err != nil {
		return Tag{}, err
	}
	return openTag(v, r)
}

// QueueTagUpdate change tout de suite le nom et/ou la couleur d'un tag dans
// la base (chiffrés ; nil : inchangé) et ajoute leur envoi à la file. Faux si
// le tag n'existe pas.
func QueueTagUpdate(ctx context.Context, mb *store.Mailbox, v *vault.Vault, id string, name, color *string, now time.Time) (bool, error) {
	var sealedName, sealedColor []byte
	if name != nil {
		sealedName = v.SealString(*name, tagAAD(id, "name"))
	}
	if color != nil {
		sealedColor = v.SealString(*color, tagAAD(id, "color"))
	}
	return mb.QueueTagUpdate(ctx, id, sealedName, sealedColor, now.UnixMilli())
}

// QueueTagDelete supprime tout de suite un tag de la base et ajoute sa
// suppression à la file. Faux si le tag n'existe pas.
func QueueTagDelete(ctx context.Context, mb *store.Mailbox, id string, now time.Time) (bool, error) {
	return mb.QueueTagDelete(ctx, id, now.UnixMilli())
}

func sealMessage(v *vault.Vault, m carbonio.Message) (store.Message, error) {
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
		Subject:    v.SealString(m.Subject, messageAAD(m.ID, "subject")),
		Sender:     v.Seal(from, []byte(messageAAD(m.ID, "sender"))),
		Recipients: v.Seal(rcpt, []byte(messageAAD(m.ID, "recipients"))),
		Fragment:   v.SealString(m.Fragment, messageAAD(m.ID, "fragment")),
	}, nil
}

func openHeader(v *vault.Vault, m store.Message) (Header, error) {
	h := Header{ID: m.ID, FolderID: m.FolderID, Date: time.UnixMilli(m.Date), Size: m.Size,
		Flags: m.Flags, HasBody: m.HasBody()}
	if m.Tags != "" {
		h.Tags = strings.Split(m.Tags, ",")
	}
	var err error
	if h.Subject, err = v.OpenString(m.Subject, messageAAD(m.ID, "subject")); err != nil {
		return h, fmt.Errorf("message %s, objet: %w", m.ID, err)
	}
	if h.Fragment, err = v.OpenString(m.Fragment, messageAAD(m.ID, "fragment")); err != nil {
		return h, fmt.Errorf("message %s, extrait: %w", m.ID, err)
	}
	from, err := v.Open(m.Sender, []byte(messageAAD(m.ID, "sender")))
	if err != nil {
		return h, fmt.Errorf("message %s, expéditeur: %w", m.ID, err)
	}
	if err := json.Unmarshal(from, &h.From); err != nil {
		return h, fmt.Errorf("message %s, expéditeur: %w", m.ID, err)
	}
	raw, err := v.Open(m.Recipients, []byte(messageAAD(m.ID, "recipients")))
	if err != nil {
		return h, fmt.Errorf("message %s, destinataires: %w", m.ID, err)
	}
	var r recipients
	if err := json.Unmarshal(raw, &r); err != nil {
		return h, fmt.Errorf("message %s, destinataires: %w", m.ID, err)
	}
	h.To, h.Cc = r.To, r.Cc
	if len(h.Cc) == 0 && len(m.Cc) > 0 {
		// Carbonio ne donne pas Cc dans une recherche : lus dans le .eml.
		if h.Cc, err = openCc(v, m.ID, m.Cc); err != nil {
			return h, fmt.Errorf("message %s, copie: %w", m.ID, err)
		}
	}
	return h, nil
}

// sealCc chiffre les Cc lus dans le .eml (colonne messages.cc).
func sealCc(v *vault.Vault, id string, cc []Address) ([]byte, error) {
	raw, err := json.Marshal(cc)
	if err != nil {
		return nil, err
	}
	return v.Seal(raw, []byte(messageAAD(id, "cc"))), nil
}

func openCc(v *vault.Vault, id string, sealed []byte) ([]Address, error) {
	raw, err := v.Open(sealed, []byte(messageAAD(id, "cc")))
	if err != nil {
		return nil, err
	}
	var cc []Address
	err = json.Unmarshal(raw, &cc)
	return cc, err
}

// LoadFolders lit et déchiffre les dossiers de la base locale.
func LoadFolders(ctx context.Context, mb *store.Mailbox, v *vault.Vault) ([]Folder, error) {
	rows, err := mb.ListFolders(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Folder, 0, len(rows))
	for _, f := range rows {
		name, err := v.OpenString(f.Name, folderAAD(f.ID))
		if err != nil {
			return nil, fmt.Errorf("dossier %s: %w", f.ID, err)
		}
		color := ""
		if f.Color != nil {
			if color, err = v.OpenString(f.Color, folderColorAAD(f.ID)); err != nil {
				return nil, fmt.Errorf("dossier %s: %w", f.ID, err)
			}
		}
		var synced time.Time
		if f.SyncedAt > 0 {
			synced = time.UnixMilli(f.SyncedAt)
		}
		out = append(out, Folder{ID: f.ID, ParentID: f.ParentID, Name: name, Color: color,
			Unread: f.Unread, Count: f.Count, SyncedAt: synced})
	}
	return out, nil
}

// LoadHeaders lit et déchiffre les en-têtes d'un dossier, du plus récent au
// plus ancien.
func LoadHeaders(ctx context.Context, mb *store.Mailbox, v *vault.Vault, folderID string) ([]Header, error) {
	rows, err := mb.ListMessages(ctx, folderID)
	if err != nil {
		return nil, err
	}
	return openHeaders(ctx, v, rows)
}

// LoadTagHeaders lit et déchiffre les en-têtes des messages qui portent le
// tag tagID, tous dossiers confondus sauf la corbeille et le spam (comme la
// recherche de Carbonio par défaut), du plus récent au plus ancien.
func LoadTagHeaders(ctx context.Context, mb *store.Mailbox, v *vault.Vault, tagID string) ([]Header, error) {
	rows, err := mb.ListTaggedMessages(ctx, tagID, store.TrashFolderID, store.SpamFolderID)
	if err != nil {
		return nil, err
	}
	return openHeaders(ctx, v, rows)
}

func openHeaders(ctx context.Context, v *vault.Vault, rows []store.Message) ([]Header, error) {
	out := make([]Header, 0, len(rows))
	for _, m := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := openHeader(v, m)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}
