package sync

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/RaoH37/rdesktop/internal/carbonio"
)

func TestSearchHeaders(t *testing.T) {
	f := newFixture(t)
	srv := f.srv
	srv.addFolder("3", "1", "Trash")
	srv.addFolder("300", "2", "Projets")
	srv.addFolder("301", "300", "Archives")
	a := srv.add("2", time.Hour, "Réunion de l'équipe")
	b := srv.add("300", 2*time.Hour, "Devis client")
	c := srv.add("301", 3*24*time.Hour, "Ancien devis")
	d := srv.add("3", time.Hour, "Devis jeté")
	e := srv.add("5", 4*time.Hour, "Réponse envoyée")
	srv.messages[a].From = carbonio.Address{Name: "Hélène Martin", Email: "helene@example.test"}
	srv.messages[b].To = []carbonio.Address{{Name: "Zoé", Email: "zoe@example.test"}}
	srv.messages[b].Flags, srv.messages[b].Tags = "fa", "64,65"
	srv.messages[c].Flags = "a"
	f.run(t)

	ctx := context.Background()
	folders, err := LoadFolders(ctx, f.engine.Mailbox)
	if err != nil {
		t.Fatal(err)
	}
	day := func(age time.Duration) time.Time {
		y, m, dd := now.Add(-age).Date()
		return time.Date(y, m, dd, 0, 0, 0, 0, time.Local)
	}
	for _, tc := range []struct {
		name string
		c    Criteria
		want []string
	}{
		{"tout, hors corbeille", Criteria{}, []string{a, b, e, c}},
		{"corbeille comprise", Criteria{IncludeTrash: true}, []string{a, d, b, e, c}},
		{"texte, accents et casse ignorés", Criteria{Text: "DEVIS"}, []string{b, c}},
		{"plusieurs mots", Criteria{Text: "devis ancien"}, []string{c}},
		{"expéditeur sans accent", Criteria{From: "helene"}, []string{a}},
		{"destinataire", Criteria{To: "zoe"}, []string{b}},
		{"expéditeur ou destinataire", Criteria{Address: "zoe@example.test"}, []string{b}},
		{"expéditeur ou destinataire (De)", Criteria{Address: "helene@example.test"}, []string{a}},
		{"expéditeur ou destinataire, nom", Criteria{Address: "hélène martin"}, []string{a}},
		{"objet", Criteria{Subject: "équipe"}, []string{a}},
		{"objet absent", Criteria{Subject: "zoé"}, nil},
		{"début de mot", Criteria{Text: "dev"}, []string{b, c}},
		{"milieu de mot", Criteria{Text: "evis"}, nil},
		{"apostrophe", Criteria{Text: "l'équipe"}, []string{a}},
		{"adresse", Criteria{From: "helene@example.test"}, []string{a}},
		{"syntaxe FTS5 non interprétée", Criteria{Text: `"devis - NEAR( OR* {subject}:`}, nil},
		{"guillemet et tiret seuls", Criteria{Text: `" - devis`}, []string{b, c}},
		{"dossier seul", Criteria{FolderID: "300"}, []string{b}},
		{"dossier et sous-dossiers", Criteria{FolderID: "2", Subfolders: true}, []string{a, b, c}},
		{"corbeille choisie", Criteria{FolderID: "3", Text: "devis"}, []string{d}},
		{"tag", Criteria{TagID: "65"}, []string{b}},
		{"suivis", Criteria{Flagged: true}, []string{b}},
		{"pièce jointe", Criteria{Attachment: true}, []string{b, c}},
		{"non lus", Criteria{Unread: true}, []string{a, e}},
		{"depuis hier", Criteria{After: day(24 * time.Hour)}, []string{a, b, e}},
		{"jusqu'à il y a 2 jours", Criteria{Before: day(2 * 24 * time.Hour)}, []string{c}},
	} {
		hs, err := SearchHeaders(ctx, f.engine.Mailbox, tc.c, folders)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, h := range hs {
			ids = append(ids, h.ID)
		}
		if !slices.Equal(ids, tc.want) {
			t.Errorf("%s : %v, attendu %v", tc.name, ids, tc.want)
		}
	}
	if !(Criteria{}).IsZero() || (Criteria{Unread: true}).IsZero() {
		t.Fatal("IsZero")
	}
}

func TestSavedSearchCodec(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	mb := f.engine.Mailbox
	after := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
	s := SavedSearch{ID: "s1", Name: "Factures d'Hélène", Created: time.UnixMilli(1000),
		Criteria: Criteria{From: "helene@example.test", Subject: "facture", After: after, Flagged: true}}
	if err := PutSavedSearch(ctx, mb, s); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSavedSearches(ctx, mb)
	if err != nil || len(got) != 1 {
		t.Fatalf("%v, %v", got, err)
	}
	g := got[0]
	if g.ID != "s1" || g.Name != s.Name || !g.Created.Equal(s.Created) || !g.Criteria.After.Equal(after) {
		t.Fatalf("relue : %+v", g)
	}
	g.Criteria.After = s.Criteria.After
	if g.Criteria != s.Criteria {
		t.Fatalf("critères : %+v", g.Criteria)
	}
}
