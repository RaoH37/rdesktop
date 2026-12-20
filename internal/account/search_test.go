package account

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/RaoH37/rdesktop/internal/carbonio"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

func TestSavedSearchesSession(t *testing.T) {
	s, _ := newService(t)
	sess := create(t, s, alice)
	ctx := context.Background()

	for _, bad := range []string{"", "   ", strings.Repeat("x", MaxSearchName+1)} {
		if _, err := sess.SaveSearch(ctx, "", bad, appsync.Criteria{}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("nom %q : %v", bad, err)
		}
	}
	factures, err := sess.SaveSearch(ctx, "", "  Factures ", appsync.Criteria{Subject: "facture"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sess.SaveSearch(ctx, "", "archives", appsync.Criteria{FolderID: "300"}); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.SaveSearch(ctx, "", "FACTURES", appsync.Criteria{}); !errors.Is(err, carbonio.ErrAlreadyExists) {
		t.Fatalf("nom pris : %v", err)
	}
	if _, err := sess.SaveSearch(ctx, "inconnue", "x", appsync.Criteria{}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("ID inconnu : %v", err)
	}
	// Remplacement (même nom à la casse près : c'est elle-même).
	if id, err := sess.SaveSearch(ctx, factures, "factures", appsync.Criteria{Subject: "facture", Unread: true}); err != nil || id != factures {
		t.Fatalf("remplacement : %s, %v", id, err)
	}
	l, err := sess.SavedSearches(ctx)
	if err != nil || len(l) != 2 || l[0].Name != "archives" || l[1].Name != "factures" || !l[1].Criteria.Unread {
		t.Fatalf("liste : %+v, %v", l, err)
	}
	if err := sess.DeleteSearch(ctx, factures); err != nil {
		t.Fatal(err)
	}
	if l, _ := sess.SavedSearches(ctx); len(l) != 1 {
		t.Fatalf("après suppression : %+v", l)
	}
	if hs, err := sess.Search(ctx, appsync.Criteria{Text: "x"}); err != nil || len(hs) != 0 {
		t.Fatalf("recherche dans une boîte vide : %v, %v", hs, err)
	}
}
