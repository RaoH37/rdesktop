package sync

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/RaoH37/rdesktop/internal/store"
	"github.com/RaoH37/rdesktop/internal/vault"
)

// Recherche locale des messages : en mémoire, après déchiffrement (pas de
// FTS5, les métadonnées sont chiffrées), sans appel au serveur. Porte sur les
// en-têtes de la base (objet, expéditeur, destinataires, extrait), pas sur le
// contenu des .eml.

// Criteria : critères d'une recherche ; tous ceux qui sont renseignés doivent
// être remplis. Les textes ignorent la casse et les accents courants.
type Criteria struct {
	// Text : chaque mot doit apparaître dans l'objet, l'expéditeur, les
	// destinataires ou l'extrait.
	Text    string `json:"text,omitempty"`
	From    string `json:"from,omitempty"`    // nom ou adresse de l'expéditeur
	To      string `json:"to,omitempty"`      // nom ou adresse d'un destinataire (À ou Cc)
	Subject string `json:"subject,omitempty"` // dans l'objet
	// FolderID : dossier ("" : tous, hors corbeille et spam sauf IncludeTrash).
	FolderID     string `json:"folder,omitempty"`
	Subfolders   bool   `json:"subfolders,omitempty"` // avec les sous-dossiers de FolderID
	IncludeTrash bool   `json:"trash,omitempty"`      // tous les dossiers : corbeille et spam compris
	TagID        string `json:"tag,omitempty"`
	// After, Before : jours de réception (inclus), à minuit heure locale ; zéro : sans limite.
	After      time.Time `json:"after,omitzero"`
	Before     time.Time `json:"before,omitzero"`
	Unread     bool      `json:"unread,omitempty"`
	Flagged    bool      `json:"flagged,omitempty"`
	Attachment bool      `json:"attachment,omitempty"`
}

// Folders renvoie les dossiers où chercher (nil : tous), d'après l'arborescence folders.
func (c Criteria) Folders(folders []Folder) map[string]bool {
	children := map[string][]string{}
	for _, f := range folders {
		children[f.ParentID] = append(children[f.ParentID], f.ID)
	}
	set := map[string]bool{}
	var add func(id string)
	add = func(id string) {
		set[id] = true
		for _, c := range children[id] {
			add(c)
		}
	}
	switch {
	case c.FolderID != "" && c.Subfolders:
		add(c.FolderID)
	case c.FolderID != "":
		set[c.FolderID] = true
	case c.IncludeTrash:
		return nil
	default:
		// Tous, sauf corbeille et spam (et leurs sous-dossiers).
		excluded := map[string]bool{}
		var skip func(id string)
		skip = func(id string) {
			excluded[id] = true
			for _, c := range children[id] {
				skip(c)
			}
		}
		skip(store.TrashFolderID)
		skip(store.SpamFolderID)
		for _, f := range folders {
			if !excluded[f.ID] {
				set[f.ID] = true
			}
		}
	}
	return set
}

// matchClear : critères sur les champs en clair, vérifiés avant de déchiffrer.
func (c Criteria) matchClear(m store.Message, folders map[string]bool) bool {
	if folders != nil && !folders[m.FolderID] {
		return false
	}
	if c.TagID != "" && !slices.Contains(strings.Split(m.Tags, ","), c.TagID) {
		return false
	}
	if !c.After.IsZero() && m.Date < c.After.UnixMilli() {
		return false
	}
	if !c.Before.IsZero() && m.Date >= c.Before.AddDate(0, 0, 1).UnixMilli() {
		return false
	}
	flags := Header{Flags: m.Flags}
	return (!c.Unread || flags.Unread()) && (!c.Flagged || flags.Flagged()) &&
		(!c.Attachment || flags.HasAttachment())
}

// matchText : critères sur les champs chiffrés, une fois déchiffrés.
func (c Criteria) matchText(h Header) bool {
	addresses := func(as ...Address) string {
		var b strings.Builder
		for _, a := range as {
			b.WriteString(a.Name + " " + a.Email + "\n")
		}
		return fold(b.String())
	}
	from := addresses(h.From)
	to := addresses(append(slices.Clone(h.To), h.Cc...)...)
	subject := fold(h.Subject)
	if !containsAll(from, c.From) || !containsAll(to, c.To) || !containsAll(subject, c.Subject) {
		return false
	}
	return containsAll(subject+"\n"+from+to+fold(h.Fragment), c.Text)
}

// containsAll : chaque mot de query apparaît dans text (déjà replié par fold).
func containsAll(text, query string) bool {
	for _, w := range strings.Fields(fold(query)) {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

// accents : lettres accentuées courantes (français, langues latines) et leur
// forme sans accent. La stdlib n'a pas de décomposition Unicode (golang.org/x/text).
var accents = strings.NewReplacer(
	"à", "a", "á", "a", "â", "a", "ã", "a", "ä", "a", "å", "a", "æ", "ae",
	"ç", "c", "è", "e", "é", "e", "ê", "e", "ë", "e",
	"ì", "i", "í", "i", "î", "i", "ï", "i", "ñ", "n",
	"ò", "o", "ó", "o", "ô", "o", "õ", "o", "ö", "o", "ø", "o", "œ", "oe",
	"ù", "u", "ú", "u", "û", "u", "ü", "u", "ý", "y", "ÿ", "y", "ß", "ss",
)

// fold : minuscules, sans accents courants.
func fold(s string) string { return accents.Replace(strings.ToLower(s)) }

// IsZero : aucun critère (la recherche renverrait tous les messages).
func (c Criteria) IsZero() bool { return c == Criteria{} }

// SearchHeaders renvoie, du plus récent au plus ancien, les en-têtes des
// messages qui remplissent c ; folders : arborescence (voir Criteria.Folders).
func SearchHeaders(ctx context.Context, mb *store.Mailbox, v *vault.Vault, c Criteria, folders []Folder) ([]Header, error) {
	rows, err := mb.ListAllMessages(ctx)
	if err != nil {
		return nil, err
	}
	in := c.Folders(folders)
	out := []Header{}
	for _, m := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !c.matchClear(m, in) {
			continue
		}
		h, err := openHeader(v, m)
		if err != nil {
			return nil, err
		}
		if c.matchText(h) {
			out = append(out, h)
		}
	}
	return out, nil
}

// SavedSearch : recherche enregistrée dans le logiciel (jamais sur le serveur).
type SavedSearch struct {
	ID       string
	Name     string
	Criteria Criteria
	Created  time.Time
}

func savedSearchAAD(id, field string) []byte { return []byte("search:" + id + ":" + field) }

// LoadSavedSearches lit et déchiffre les recherches enregistrées.
func LoadSavedSearches(ctx context.Context, mb *store.Mailbox, v *vault.Vault) ([]SavedSearch, error) {
	rows, err := mb.ListSavedSearches(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]SavedSearch, 0, len(rows))
	for _, r := range rows {
		s := SavedSearch{ID: r.ID, Created: time.UnixMilli(r.Created)}
		if s.Name, err = v.OpenString(r.Name, string(savedSearchAAD(r.ID, "name"))); err != nil {
			return nil, fmt.Errorf("recherche %s, nom: %w", r.ID, err)
		}
		raw, err := v.Open(r.Criteria, savedSearchAAD(r.ID, "criteria"))
		if err != nil {
			return nil, fmt.Errorf("recherche %s, critères: %w", r.ID, err)
		}
		if err := json.Unmarshal(raw, &s.Criteria); err != nil {
			return nil, fmt.Errorf("recherche %s, critères: %w", r.ID, err)
		}
		out = append(out, s)
	}
	return out, nil
}

// PutSavedSearch chiffre et enregistre s (création ou remplacement).
func PutSavedSearch(ctx context.Context, mb *store.Mailbox, v *vault.Vault, s SavedSearch) error {
	raw, err := json.Marshal(s.Criteria)
	if err != nil {
		return err
	}
	return mb.PutSavedSearch(ctx, store.SavedSearch{
		ID:       s.ID,
		Name:     v.SealString(s.Name, string(savedSearchAAD(s.ID, "name"))),
		Criteria: v.Seal(raw, savedSearchAAD(s.ID, "criteria")),
		Created:  s.Created.UnixMilli(),
	})
}
