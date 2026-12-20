package store

import (
	"context"
	"testing"
)

func TestSavedSearches(t *testing.T) {
	ctx := context.Background()
	m := openTestMailbox(t)
	if l, err := m.ListSavedSearches(ctx); err != nil || len(l) != 0 {
		t.Fatalf("vide : %v, %v", l, err)
	}
	for _, s := range []SavedSearch{
		{ID: "b", Name: []byte("n2"), Criteria: []byte("c2"), Created: 20},
		{ID: "a", Name: []byte("n1"), Criteria: []byte("c1"), Created: 10},
	} {
		if err := m.PutSavedSearch(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	// Remplacement : nom et critères changent, created reste.
	if err := m.PutSavedSearch(ctx, SavedSearch{ID: "a", Name: []byte("n1bis"), Criteria: []byte("c1bis"), Created: 99}); err != nil {
		t.Fatal(err)
	}
	l, err := m.ListSavedSearches(ctx)
	if err != nil || len(l) != 2 || l[0].ID != "a" || string(l[0].Name) != "n1bis" ||
		string(l[0].Criteria) != "c1bis" || l[0].Created != 10 || l[1].ID != "b" {
		t.Fatalf("liste : %+v, %v", l, err)
	}
	if err := m.DeleteSavedSearch(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteSavedSearch(ctx, "absente"); err != nil {
		t.Fatal(err)
	}
	if l, _ := m.ListSavedSearches(ctx); len(l) != 1 || l[0].ID != "b" {
		t.Fatalf("après suppression : %+v", l)
	}
}
