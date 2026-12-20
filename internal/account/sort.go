package account

import (
	"cmp"
	"context"
	"slices"
	"strings"

	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// FolderSort : paramétrage du tri de la liste des messages d'un dossier
// (vue du dossier). Préférence locale du compte, jamais envoyée au serveur.
//
// Les critères « en premier » forment des groupes, dans cet ordre : non lus,
// puis messages où le compte est dans « À » ; la date départage à l'intérieur
// d'un groupe. (Pas de tri sur Cc : Carbonio ne le donne pas dans une
// recherche, il ne serait connu que pour les messages dont le .eml est stocké.)
type FolderSort struct {
	Ascending   bool // plus anciens d'abord (par défaut : plus récents d'abord)
	UnreadFirst bool
	ToMeFirst   bool // le compte est dans « À »
}

// Mots de la préférence, dans l'ordre d'écriture.
const (
	sortWordAsc    = "asc"
	sortWordUnread = "unread"
	sortWordTo     = "to"
)

// prefFolderSort : clé de la préférence d'un dossier (ID du dossier en clair,
// comme dans la table folders).
func prefFolderSort(folderID string) string { return "sort:" + folderID }

func (f FolderSort) String() string {
	var w []string
	for _, x := range []struct {
		on   bool
		word string
	}{{f.Ascending, sortWordAsc}, {f.UnreadFirst, sortWordUnread}, {f.ToMeFirst, sortWordTo}} {
		if x.on {
			w = append(w, x.word)
		}
	}
	return strings.Join(w, ",")
}

// parseFolderSort lit la préférence ; un mot inconnu est ignoré.
func parseFolderSort(s string) FolderSort {
	var f FolderSort
	for _, w := range strings.Split(s, ",") {
		switch w {
		case sortWordAsc:
			f.Ascending = true
		case sortWordUnread:
			f.UnreadFirst = true
		case sortWordTo:
			f.ToMeFirst = true
		}
	}
	return f
}

// FolderSort renvoie le tri du dossier (par défaut : plus récents d'abord).
func (s *Session) FolderSort(ctx context.Context, folderID string) (FolderSort, error) {
	v, ok, err := s.Mailbox.GetPref(ctx, prefFolderSort(folderID))
	if err != nil || !ok {
		return FolderSort{}, err
	}
	return parseFolderSort(v), nil
}

// SetFolderSort enregistre le tri du dossier.
func (s *Session) SetFolderSort(ctx context.Context, folderID string, f FolderSort) error {
	if folderID == "" {
		return ErrInvalidInput
	}
	return s.Mailbox.SetPref(ctx, prefFolderSort(folderID), f.String())
}

// SortHeaders trie hs selon f ; me : adresses du compte (casse ignorée).
// Tri stable : à date égale, l'ordre de la base est conservé.
func SortHeaders(hs []appsync.Header, f FolderSort, me ...string) {
	isMe := func(as []appsync.Address) bool {
		return slices.ContainsFunc(as, func(a appsync.Address) bool {
			return slices.ContainsFunc(me, func(m string) bool { return strings.EqualFold(a.Email, m) })
		})
	}
	// group : 0 pour le premier groupe ; les critères désactivés comptent 0.
	group := func(h appsync.Header) (g int) {
		if f.UnreadFirst && !h.Unread() {
			g += 2
		}
		if f.ToMeFirst && !isMe(h.To) {
			g++
		}
		return g
	}
	slices.SortStableFunc(hs, func(a, b appsync.Header) int {
		if c := cmp.Compare(group(a), group(b)); c != 0 {
			return c
		}
		if f.Ascending {
			return a.Date.Compare(b.Date)
		}
		return b.Date.Compare(a.Date)
	})
}
