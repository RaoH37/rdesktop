package carbonio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/RaoH37/gosoap/v2/zimbraConnector"
	"github.com/RaoH37/gosoap/v2/zimbraMail"
	"github.com/RaoH37/gosoap/v2/zmailbox"
)

var (
	// ErrAuthExpired : le token n'est plus accepté, il faut se reconnecter.
	ErrAuthExpired = errors.New("session expirée")
	// ErrNotFound : l'élément n'existe plus sur le serveur.
	ErrNotFound = errors.New("élément introuvable sur le serveur")
)

// Codes de faute signalant un token expiré ou absent.
const (
	faultAuthExpired  = "service.AUTH_EXPIRED"
	faultAuthRequired = "service.AUTH_REQUIRED"
	faultNoSuchMsg    = "mail.NO_SUCH_MSG"
	faultNoSuchItem   = "mail.NO_SUCH_ITEM"
	faultNoSuchTag    = "mail.NO_SUCH_TAG"
	faultExists       = "mail.ALREADY_EXISTS"
	faultInvalidName  = "mail.INVALID_NAME"
)

// MaxPageSize : le serveur plafonne limit à 1000 résultats par page.
const MaxPageSize = 1000

// rootFolderID : dossier racine de la boîte, jamais affiché.
const rootFolderID = "1"

// Folder est un dossier de mails, à plat (ParentID donne l'arborescence).
type Folder struct {
	ID       string
	ParentID string
	Name     string
	View     string
	Flags    string
	Unread   int
	Count    int // n : nombre de messages
	ModSeq   int // i4ms : change à chaque entrée, sortie ou changement de drapeau
	// Couleur choisie dans Carbonio : RGB ("#RRGGBB") si elle est
	// personnalisée, sinon Color, index de la palette (0 : aucune).
	Color int
	RGB   string
}

// Address est une adresse email avec son nom affiché.
type Address struct {
	Name  string `json:"n,omitempty"`
	Email string `json:"e"`
}

// Message est l'en-tête d'un message, tel que renvoyé par SearchRequest.
type Message struct {
	ID       string
	FolderID string
	Date     time.Time
	Size     int64
	Flags    string // u non lu, f suivi, a pièce jointe, r répondu, w transféré, d brouillon
	Tags     string
	ModSeq   int
	Rev      int
	Subject  string
	Fragment string
	From     Address
	To       []Address
	Cc       []Address
}

// Page est une page de résultats de recherche.
type Page struct {
	Messages []Message
	More     bool
}

// Mailbox est une boîte authentifiée par un token.
type Mailbox struct {
	zm *zmailbox.ZMailbox
}

// Mailbox renvoie une boîte authentifiée par token. Pas d'appel réseau.
// trace (peut être nil) reçoit les échanges SOAP quand il est actif.
func (c *Client) Mailbox(soapURL string, token Token, trace *slog.Logger) *Mailbox {
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 60 * time.Second
	}
	opts := []zmailbox.ZMailboxOption{
		zmailbox.WithToken(token.Raw),
		zmailbox.WithUserAgent("rdesktop"),
		zmailbox.WithTimeout(timeout),
	}
	if c.HTTP != nil {
		opts = append(opts, zmailbox.WithHTTPClient(c.HTTP))
	}
	opts = append(opts, traceOptions(trace)...)
	return &Mailbox{zm: zmailbox.New(soapURL, opts...)}
}

// Folders renvoie les dossiers de mails, à plat, sans la racine ni les
// dossiers partagés (points de montage) ni les dossiers de recherche.
func (m *Mailbox) Folders(ctx context.Context) ([]Folder, error) {
	resp, err := m.zm.WithContext(ctx).GetFolderRequest(zimbraMail.FolderViewMessage)
	if err != nil {
		return nil, mapMailError(ctx, err)
	}
	var out []Folder
	var walk func(fs []zimbraMail.FolderResponse)
	walk = func(fs []zimbraMail.FolderResponse) {
		for _, f := range fs {
			if f.ID != rootFolderID && isMailView(f.View) {
				out = append(out, Folder{
					ID: f.ID, ParentID: f.ParentID, Name: f.Name, View: f.View, Flags: f.Flags,
					Unread: f.UnRead, Count: f.Count, ModSeq: f.ImapModSeq,
					Color: f.Color, RGB: f.RGB,
				})
			}
			walk(f.Folders)
		}
	}
	walk(resp.Content.Folders)
	return out, nil
}

// isMailView : vue vide (dossiers système) ou "message".
func isMailView(v string) bool {
	return v == "" || v == string(zimbraMail.FolderViewMessage)
}

// Search renvoie une page de messages correspondant à query, du plus récent
// au plus ancien, avec leur modseq.
func (m *Mailbox) Search(ctx context.Context, query string, offset, limit int) (Page, error) {
	resp, err := m.zm.WithContext(ctx).SearchRequest([]string{zimbraMail.SearchTypeMessage},
		offset, min(limit, MaxPageSize), query, func(r *zimbraMail.SearchRequest) {
			r.Content.ResultMode = zimbraMail.ResultModeModseq
			r.Content.SortBy = zimbraMail.SortByDateDesc
			// Sans fetch, le serveur ne renvoie que l'expéditeur (e) et ignore
			// les en-têtes demandés. fetch=all ajoute les destinataires « À » ;
			// max=1 réduit le corps inclus à presque rien. Carbonio ne renvoie
			// pas Cc dans une recherche : demandé quand même, au cas où.
			r.Content.Fetch = zimbraMail.FetchAll
			r.Content.MaxInlinedLength = 1
			r.Content.Headers = []zimbraMail.AttributeName{{Name: "To"}, {Name: "Cc"}}
		})
	if err != nil {
		return Page{}, mapMailError(ctx, err)
	}
	page := Page{More: bool(resp.Content.More), Messages: make([]Message, 0, len(resp.Content.Messages))}
	for _, mi := range resp.Content.Messages {
		page.Messages = append(page.Messages, convertMessage(mi))
	}
	return page, nil
}

// SearchIDs renvoie une page d'ID de messages correspondant à query.
func (m *Mailbox) SearchIDs(ctx context.Context, query string, offset, limit int) (ids []string, more bool, err error) {
	resp, err := m.zm.WithContext(ctx).SearchRequest([]string{zimbraMail.SearchTypeMessage},
		offset, min(limit, MaxPageSize), query, func(r *zimbraMail.SearchRequest) {
			r.Content.ResultMode = zimbraMail.ResultModeIDs
			r.Content.SortBy = zimbraMail.SortByDateDesc
		})
	if err != nil {
		return nil, false, mapMailError(ctx, err)
	}
	return resp.Content.IDs(), bool(resp.Content.More), nil
}

// Content ouvre le contenu brut (.eml) d'un message, en flux. L'appelant
// doit le fermer ; ctx borne toute la lecture.
func (m *Mailbox) Content(ctx context.Context, id string) (io.ReadCloser, error) {
	r, err := m.zm.WithContext(ctx).GetMessageContent(id)
	if err != nil {
		return nil, mapMailError(ctx, err)
	}
	return r, nil
}

// Opérations acceptées par MsgAction (MsgActionRequest, jamais
// ConvActionRequest).
var msgOps = map[string]zimbraMail.ItemOperation{
	"read":   zimbraMail.ItemOperationRead,
	"!read":  zimbraMail.ItemOperationRead.Not(),
	"flag":   zimbraMail.ItemOperationFlag,
	"!flag":  zimbraMail.ItemOperationFlag.Not(),
	"move":   zimbraMail.ItemOperationMove,
	"trash":  zimbraMail.ItemOperationTrash,
	"delete": zimbraMail.ItemOperationDelete,
}

// MsgAction applique op ("read", "!read", "flag", "!flag", "move", "trash",
// "delete") aux messages ids. folderID est le dossier cible de "move".
func (m *Mailbox) MsgAction(ctx context.Context, op string, ids []string, folderID string) error {
	zop, ok := msgOps[op]
	if !ok {
		return fmt.Errorf("opération %q non prise en charge", op)
	}
	action := zimbraMail.NewActionSelector(zop, ids...)
	if zop == zimbraMail.ItemOperationMove {
		action = action.WithFolder(folderID)
	}
	resp, err := m.zm.WithContext(ctx).MsgActionRequest(action)
	if err != nil {
		return mapMailError(ctx, err)
	}
	// Le serveur peut répondre sans faute en listant les ID introuvables.
	if nei := resp.Content.Action.NonExistentIDs; nei != "" {
		return fmt.Errorf("%w: %d message(s) absent(s)", ErrNotFound, len(strings.Split(nei, ",")))
	}
	return nil
}

// CreateFolder crée un dossier de messages name dans parentID et renvoie
// le dossier créé (ID attribué par le serveur).
func (m *Mailbox) CreateFolder(ctx context.Context, parentID, name string) (Folder, error) {
	resp, err := m.zm.WithContext(ctx).CreateFolderRequest(name, zimbraMail.FolderViewMessage, parentID, nil)
	if err != nil {
		return Folder{}, mapMailError(ctx, err)
	}
	if len(resp.Content.Folder) == 0 || resp.Content.Folder[0].ID == "" {
		return Folder{}, fmt.Errorf("%w: réponse sans dossier", ErrServer)
	}
	f := resp.Content.Folder[0]
	parent := f.ParentID
	if parent == "" {
		parent = parentID
	}
	return Folder{ID: f.ID, ParentID: parent, Name: f.Name, View: string(f.View)}, nil
}

// SetFolderColor change la couleur d'un dossier (FolderActionRequest
// op=color) : "#RRGGBB" (personnalisée), index "1"…"9" de la palette, ou ""
// pour aucune couleur.
func (m *Mailbox) SetFolderColor(ctx context.Context, id, color string) error {
	n, rgb, err := colorFields(color)
	if err != nil {
		return err
	}
	action := zimbraMail.NewFolderActionSelector(zimbraMail.ItemOperationColor, id)
	if rgb != "" {
		action = action.WithRGB(rgb)
	} else {
		action = action.WithColor(n)
	}
	resp, err := m.zm.WithContext(ctx).FolderActionRequest(action)
	if err != nil {
		return mapMailError(ctx, err)
	}
	if nei := resp.Content.Action.NonExistentIDs; nei != "" {
		return fmt.Errorf("%w: dossier absent", ErrNotFound)
	}
	return nil
}

// colorFields traduit une couleur de l'appli ("#RRGGBB", "1"…"9" ou "")
// en champs Zimbra : rgb si elle est personnalisée, sinon l'index color.
func colorFields(color string) (n int8, rgb string, err error) {
	switch {
	case strings.HasPrefix(color, "#"):
		return 0, color, nil
	case color == "":
		return 0, "", nil
	}
	i, err := strconv.Atoi(color)
	if err != nil || i < 1 || i > 9 {
		return 0, "", fmt.Errorf("couleur incorrecte")
	}
	return int8(i), "", nil
}

// Tag est un tag de la boîte.
type Tag struct {
	ID     string
	Name   string
	Color  int    // index de la palette, 0 : aucune
	RGB    string // "#RRGGBB" si la couleur est personnalisée
	Unread int
	Count  int
}

// Tags renvoie les tags de la boîte (GetTagRequest).
func (m *Mailbox) Tags(ctx context.Context) ([]Tag, error) {
	resp, err := m.zm.WithContext(ctx).GetTagRequest()
	if err != nil {
		return nil, mapMailError(ctx, err)
	}
	out := make([]Tag, 0, len(resp.Content.Tags))
	for _, t := range resp.Content.Tags {
		out = append(out, Tag{ID: t.ID, Name: t.Name, Color: t.Color, RGB: t.RGB,
			Unread: t.Unread, Count: t.Count})
	}
	return out, nil
}

// CreateTag crée un tag name de couleur color ("#RRGGBB", "1"…"9" ou "")
// et renvoie le tag créé (ID attribué par le serveur).
func (m *Mailbox) CreateTag(ctx context.Context, name, color string) (Tag, error) {
	n, rgb, err := colorFields(color)
	if err != nil {
		return Tag{}, err
	}
	resp, err := m.zm.WithContext(ctx).CreateTagRequest(name, func(r *zimbraMail.CreateTagRequest) {
		r.Content.Tag.Color, r.Content.Tag.RGB = n, rgb
	})
	if err != nil {
		return Tag{}, mapMailError(ctx, err)
	}
	if len(resp.Content.Tag) == 0 || resp.Content.Tag[0].ID == "" {
		return Tag{}, fmt.Errorf("%w: réponse sans tag", ErrServer)
	}
	t := resp.Content.Tag[0]
	return Tag{ID: t.ID, Name: t.Name, Color: t.Color, RGB: t.RGB}, nil
}

// RenameTag renomme un tag (TagActionRequest op=rename).
func (m *Mailbox) RenameTag(ctx context.Context, id, name string) error {
	return m.tagAction(ctx, zimbraMail.NewTagActionSelector(zimbraMail.ItemOperationRename, id).WithName(name))
}

// SetTagColor change la couleur d'un tag (TagActionRequest op=color), même
// valeur que SetFolderColor.
func (m *Mailbox) SetTagColor(ctx context.Context, id, color string) error {
	n, rgb, err := colorFields(color)
	if err != nil {
		return err
	}
	action := zimbraMail.NewTagActionSelector(zimbraMail.ItemOperationColor, id)
	if rgb != "" {
		action = action.WithRGB(rgb)
	} else {
		action = action.WithColor(n)
	}
	return m.tagAction(ctx, action)
}

// DeleteTag supprime un tag (TagActionRequest op=delete) ; les messages
// perdent ce tag.
func (m *Mailbox) DeleteTag(ctx context.Context, id string) error {
	return m.tagAction(ctx, zimbraMail.NewTagActionSelector(zimbraMail.ItemOperationDelete, id))
}

func (m *Mailbox) tagAction(ctx context.Context, action zimbraMail.TagActionSelector) error {
	resp, err := m.zm.WithContext(ctx).TagActionRequest(action)
	if err != nil {
		return mapMailError(ctx, err)
	}
	if nei := resp.Content.Action.NonExistentIDs; nei != "" {
		return fmt.Errorf("%w: tag absent", ErrNotFound)
	}
	return nil
}

// InFolderQuery : messages du dossier id (sous-dossiers exclus).
func InFolderQuery(id string) string { return zimbraMail.InFolderQuery(id) }

// ModifiedSinceQuery : messages du dossier id modifiés après modseq.
func ModifiedSinceQuery(id string, modseq int) string {
	return zimbraMail.InFolderQuery(id) + " " + zimbraMail.ModifiedSinceQuery(modseq)
}

func convertMessage(mi zimbraMail.MessageInfo) Message {
	msg := Message{
		ID: mi.ID, FolderID: mi.FolderID, Date: time.UnixMilli(mi.Date), Size: mi.Size,
		Flags: mi.Flags, Tags: mi.Tags, ModSeq: mi.ModifiedSequence, Rev: mi.Revision,
		Subject: string(mi.Subject), Fragment: string(mi.Fragment),
	}
	for _, e := range mi.Emails {
		a := Address{Name: e.Personal, Email: e.Address}
		switch e.Type {
		case zimbraMail.EmailAddressFrom:
			msg.From = a
		case zimbraMail.EmailAddressTo:
			msg.To = append(msg.To, a)
		case zimbraMail.EmailAddressCc:
			msg.Cc = append(msg.Cc, a)
		}
	}
	// Repli : en-têtes bruts, si les adresses analysées ne les donnent pas.
	if len(msg.To) == 0 {
		msg.To = ParseAddressList(mi.HeaderValues("To"))
	}
	if len(msg.Cc) == 0 {
		msg.Cc = ParseAddressList(mi.HeaderValues("Cc"))
	}
	return msg
}

// ParseAddressList lit les adresses d'en-têtes To ou Cc (une valeur par
// en-tête), mots encodés (=?UTF-8?…?=) compris. Jeu de caractères inconnu de
// la stdlib : le nom reste encodé, l'adresse est gardée. Valeur illisible :
// ignorée. Pas d'appel réseau (sert aussi aux .eml, voir sync).
func ParseAddressList(values []string) []Address {
	strict := mail.AddressParser{WordDecoder: new(mime.WordDecoder)}
	lax := mail.AddressParser{WordDecoder: &mime.WordDecoder{
		CharsetReader: func(_ string, r io.Reader) (io.Reader, error) { return r, nil },
	}}
	var out []Address
	for _, v := range values {
		list, err := strict.ParseList(v)
		if err != nil {
			if list, err = lax.ParseList(v); err != nil {
				continue
			}
		}
		for _, a := range list {
			out = append(out, Address{Name: a.Name, Email: a.Address})
		}
	}
	return out
}

// mapMailError complète mapError avec les cas des appels de boîte.
func mapMailError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var httpErr *zimbraConnector.HTTPError
	if errors.As(err, &httpErr) {
		switch httpErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return fmt.Errorf("%w: %w", ErrAuthExpired, err)
		case http.StatusNotFound:
			return fmt.Errorf("%w: %w", ErrNotFound, err)
		}
	}
	switch zimbraConnector.FaultCode(err) {
	case faultAuthExpired, faultAuthRequired:
		return fmt.Errorf("%w: %w", ErrAuthExpired, err)
	case faultNoSuchMsg, faultNoSuchItem, faultNoSuchTag:
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	case faultExists:
		return fmt.Errorf("%w: %w", ErrAlreadyExists, err)
	case faultInvalidName:
		return fmt.Errorf("%w: %w", ErrInvalidName, err)
	}
	return mapError(ctx, err)
}
