package account

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RaoH37/rdesktop/internal/carbonio"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// Recherches : locales (base du compte, en mémoire), jamais envoyées au
// serveur, comme les recherches enregistrées (Carbonio les a retirées).

// MaxSearchName : longueur maximale du nom d'une recherche enregistrée.
const MaxSearchName = 128

// Search renvoie les messages de la base locale qui remplissent c, du plus
// récent au plus ancien.
func (s *Session) Search(ctx context.Context, c appsync.Criteria) ([]appsync.Header, error) {
	folders, err := s.Folders(ctx)
	if err != nil {
		return nil, err
	}
	return appsync.SearchHeaders(ctx, s.Mailbox, s.Vault, c, folders)
}

// SavedSearches renvoie les recherches enregistrées, triées par nom.
func (s *Session) SavedSearches(ctx context.Context) ([]appsync.SavedSearch, error) {
	l, err := appsync.LoadSavedSearches(ctx, s.Mailbox, s.Vault)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(l, func(a, b appsync.SavedSearch) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return l, nil
}

// SaveSearch enregistre c sous le nom name : id "" crée une recherche, sinon
// remplace celle-ci (nom compris). Un nom déjà pris par une autre recherche
// (casse ignorée) est refusé (carbonio.ErrAlreadyExists). Renvoie l'ID.
func (s *Session) SaveSearch(ctx context.Context, id, name string, c appsync.Criteria) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", fmt.Errorf("%w : nom de recherche vide", ErrInvalidInput)
	case utf8.RuneCountInString(name) > MaxSearchName:
		return "", fmt.Errorf("%w : nom de recherche trop long (%d caractères au plus)", ErrInvalidInput, MaxSearchName)
	}
	existing, err := appsync.LoadSavedSearches(ctx, s.Mailbox, s.Vault)
	if err != nil {
		return "", err
	}
	saved := appsync.SavedSearch{ID: id, Name: name, Criteria: c, Created: time.Now()}
	found := id == ""
	for _, e := range existing {
		switch {
		case e.ID == id:
			saved.Created, found = e.Created, true
		case strings.EqualFold(e.Name, name):
			return "", fmt.Errorf("%w : recherche « %s »", carbonio.ErrAlreadyExists, e.Name)
		}
	}
	if !found {
		return "", fmt.Errorf("%w : recherche introuvable", ErrInvalidInput)
	}
	if saved.ID == "" {
		saved.ID = newSearchID()
	}
	if err := appsync.PutSavedSearch(ctx, s.Mailbox, s.Vault, saved); err != nil {
		return "", err
	}
	s.log().Info("recherche enregistrée", "search_id", saved.ID)
	return saved.ID, nil
}

// DeleteSearch supprime une recherche enregistrée.
func (s *Session) DeleteSearch(ctx context.Context, id string) error {
	if err := s.Mailbox.DeleteSavedSearch(ctx, id); err != nil {
		return err
	}
	s.log().Info("recherche supprimée", "search_id", id)
	return nil
}

// newSearchID : identifiant aléatoire (pas de compteur : rien à synchroniser).
func newSearchID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}
