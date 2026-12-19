package ui

import (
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
	var gotIndex int
	var gotPos fyne.Position
	r := newTagRow(func(i int, pos fyne.Position) { gotIndex, gotPos = i, pos })
	r.set(2, appsync.Tag{ID: "64", Name: "Important", Color: "5"})
	if r.name.Text != "Important" || r.icon.Resource == tagIcon {
		t.Fatalf("ligne : %q, icône non colorée", r.name.Text)
	}
	r.TappedSecondary(&fyne.PointEvent{AbsolutePosition: fyne.NewPos(3, 4)})
	if gotIndex != 2 || gotPos != fyne.NewPos(3, 4) {
		t.Fatalf("menu : %d %v", gotIndex, gotPos)
	}
	r.set(0, appsync.Tag{ID: "65", Name: "Perso"})
	if r.icon.Resource != tagIcon {
		t.Fatal("tag sans couleur : icône colorée")
	}
}
