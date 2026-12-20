package sync

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/RaoH37/rdesktop/internal/store"
)

// Recherche locale des messages, sans appel au serveur : une requête SQL sur
// la base du compte, avec l'index plein texte FTS5 (messages_fts) pour les
// textes. Porte sur les en-têtes de la base (objet, expéditeur,
// destinataires, extrait), pas sur le contenu des .eml.

// Criteria : critères d'une recherche ; tous ceux qui sont renseignés doivent
// être remplis. Les textes ignorent la casse et les accents ; chaque mot
// cherché est un début de mot du champ (« jean » trouve « Jean-Pierre »,
// pas « Dujean »).
type Criteria struct {
	// Text : chaque mot doit apparaître dans l'objet, l'expéditeur, les
	// destinataires ou l'extrait.
	Text    string `json:"text,omitempty"`
	From    string `json:"from,omitempty"`    // nom ou adresse de l'expéditeur
	To      string `json:"to,omitempty"`      // nom ou adresse d'un destinataire (À ou Cc)
	Address string `json:"address,omitempty"` // nom ou adresse de l'expéditeur ou d'un destinataire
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

// Query traduit c en requête sur la base ; folders : arborescence des
// dossiers, pour les sous-dossiers et l'exclusion de la corbeille et du spam.
func (c Criteria) Query(folders []Folder) store.MessageQuery {
	children := map[string][]string{}
	for _, f := range folders {
		children[f.ParentID] = append(children[f.ParentID], f.ID)
	}
	var tree func(ids []string, id string) []string
	tree = func(ids []string, id string) []string {
		ids = append(ids, id)
		for _, c := range children[id] {
			ids = tree(ids, c)
		}
		return ids
	}
	q := store.MessageQuery{
		TagID: c.TagID, Unread: c.Unread, Flagged: c.Flagged, WithAttachment: c.Attachment,
	}
	switch {
	case c.FolderID != "" && c.Subfolders:
		q.InFolders = tree(nil, c.FolderID)
	case c.FolderID != "":
		q.InFolders = []string{c.FolderID}
	case !c.IncludeTrash:
		// Tous, sauf corbeille et spam (et leurs sous-dossiers).
		q.ExceptFolders = tree(tree(nil, store.TrashFolderID), store.SpamFolderID)
	}
	if !c.After.IsZero() {
		q.After = c.After.UnixMilli()
	}
	if !c.Before.IsZero() {
		q.Before = c.Before.AddDate(0, 0, 1).UnixMilli()
	}
	var match []string
	for _, f := range []struct{ column, text string }{
		{"", c.Text}, {"sender", c.From}, {"recipients", c.To}, {"sender recipients", c.Address},
		{"subject", c.Subject},
	} {
		match = append(match, ftsTerms(f.column, f.text)...)
	}
	q.Match = strings.Join(match, " AND ")
	return q
}

// ftsTerms : un terme FTS5 par mot de text, cherché en début de mot
// ("mot"*), dans column ("" : toutes les colonnes ; plusieurs colonnes
// séparées par des espaces : l'une ou l'autre). Les mots sont des
// chaînes entre guillemets : aucun caractère n'est interprété par FTS5 ; un
// mot sans lettre ni chiffre (« - ») est ignoré.
func ftsTerms(column, text string) []string {
	var out []string
	for _, w := range strings.Fields(text) {
		if !strings.ContainsFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			continue
		}
		term := `"` + strings.ReplaceAll(w, `"`, `""`) + `"*`
		if column != "" {
			term = "{" + column + "}: " + term
		}
		out = append(out, term)
	}
	return out
}

// IsZero : aucun critère (la recherche renverrait tous les messages).
func (c Criteria) IsZero() bool { return c == Criteria{} }

// SearchHeaders renvoie, du plus récent au plus ancien, les en-têtes des
// messages qui remplissent c ; folders : arborescence (voir Criteria.Query).
func SearchHeaders(ctx context.Context, mb *store.Mailbox, c Criteria, folders []Folder) ([]Header, error) {
	rows, err := mb.SearchMessages(ctx, c.Query(folders))
	if err != nil {
		return nil, err
	}
	return toHeaders(ctx, rows)
}

// SavedSearch : recherche enregistrée dans le logiciel (jamais sur le serveur).
type SavedSearch struct {
	ID       string
	Name     string
	Criteria Criteria
	Created  time.Time
}

// LoadSavedSearches lit les recherches enregistrées.
func LoadSavedSearches(ctx context.Context, mb *store.Mailbox) ([]SavedSearch, error) {
	rows, err := mb.ListSavedSearches(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]SavedSearch, 0, len(rows))
	for _, r := range rows {
		s := SavedSearch{ID: r.ID, Name: r.Name, Created: time.UnixMilli(r.Created)}
		if err := json.Unmarshal([]byte(r.Criteria), &s.Criteria); err != nil {
			return nil, fmt.Errorf("recherche %s, critères: %w", r.ID, err)
		}
		out = append(out, s)
	}
	return out, nil
}

// PutSavedSearch enregistre s (création ou remplacement).
func PutSavedSearch(ctx context.Context, mb *store.Mailbox, s SavedSearch) error {
	raw, err := json.Marshal(s.Criteria)
	if err != nil {
		return err
	}
	return mb.PutSavedSearch(ctx, store.SavedSearch{
		ID: s.ID, Name: s.Name, Criteria: string(raw), Created: s.Created.UnixMilli(),
	})
}
