package ui

import (
	"image/color"
	"slices"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

func TestSortTags(t *testing.T) {
	tags := []appsync.Tag{{ID: "3", Name: "perso"}, {ID: "1", Name: "Urgent"}, {ID: "2", Name: "Factures"}, {ID: "0", Name: "factures"}}
	sortTags(tags)
	var ids []string
	for _, x := range tags {
		ids = append(ids, x.ID)
	}
	if !slices.Equal(ids, []string{"0", "2", "3", "1"}) {
		t.Fatalf("ordre = %v", ids)
	}
}

func TestTagRow(t *testing.T) {
	test.NewTempApp(t)
	var gotIndex, tapped int
	var gotPos fyne.Position
	r := newTagRow(func(i int) { tapped = i }, func(i int, pos fyne.Position) { gotIndex, gotPos = i, pos })
	r.set(2, appsync.Tag{ID: "64", Name: "Important", Color: "5"})
	if r.name.Text != "Important" || r.icon.Resource == tagIcon {
		t.Fatalf("ligne : %q, icône non colorée", r.name.Text)
	}
	r.TappedSecondary(&fyne.PointEvent{AbsolutePosition: fyne.NewPos(3, 4)})
	if gotIndex != 2 || gotPos != fyne.NewPos(3, 4) {
		t.Fatalf("menu : %d %v", gotIndex, gotPos)
	}
	// La ligne gère le clic droit : le pilote lui envoie aussi le clic gauche,
	// qui n'atteindrait jamais la liste si elle ne le traitait pas.
	var o fyne.CanvasObject = r
	tap, ok := o.(fyne.Tappable)
	if !ok {
		t.Fatal("tagRow ne gère pas le clic gauche")
	}
	tap.Tapped(&fyne.PointEvent{})
	if tapped != 2 {
		t.Fatalf("clic : index %d", tapped)
	}
	r.set(0, appsync.Tag{ID: "65", Name: "Perso"})
	if r.icon.Resource != tagIcon {
		t.Fatal("tag sans couleur : icône colorée")
	}
}

func TestMessageTagColor(t *testing.T) {
	colors := tagColors([]appsync.Tag{{ID: "64", Color: "5"}, {ID: "65", Color: "#3366CC"}, {ID: "66"}})
	for _, tc := range []struct {
		ids  []string
		want string
	}{
		{nil, ""},
		{[]string{"65", "64"}, "#3366CC"}, // le premier tag
		{[]string{"64", "65"}, "5"},
		{[]string{"99", "64"}, "5"}, // tag inconnu (supprimé) sauté
		{[]string{"66", "64"}, ""},  // premier tag sans couleur
	} {
		if got := messageTagColor(tc.ids, colors); got != tc.want {
			t.Errorf("%v : %q, attendu %q", tc.ids, got, tc.want)
		}
	}
	if c := tagBackground("#3366CC"); c != (color.NRGBA{R: 0x33, G: 0x66, B: 0xcc, A: tagBackgroundAlpha}) {
		t.Fatalf("fond = %v", c)
	}
	if c := tagBackground(""); c != color.Transparent {
		t.Fatalf("fond sans tag = %v", c)
	}
}
