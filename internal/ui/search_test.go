package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
)

func TestSearchRow(t *testing.T) {
	test.NewTempApp(t)
	tapped, menu := -1, -1
	r := newSearchRow(func(i int) { tapped = i }, func(i int, _ fyne.Position) { menu = i })
	r.set(2, "Factures")
	if r.name.Text != "Factures" {
		t.Fatalf("recherche : %q", r.name.Text)
	}
	// Clic droit géré : le clic gauche doit l'être aussi (voir tagRow).
	var o fyne.CanvasObject = r
	tap, ok := o.(fyne.Tappable)
	if !ok {
		t.Fatal("searchRow ne gère pas le clic gauche")
	}
	tap.Tapped(&fyne.PointEvent{})
	r.TappedSecondary(&fyne.PointEvent{})
	if tapped != 2 || menu != 2 {
		t.Fatalf("clic %d, menu %d", tapped, menu)
	}
}

func TestPick(t *testing.T) {
	ids := []string{"", "2", "300"}
	if pick(ids, 2) != "300" || pick(ids, -1) != "" || pick(ids, 3) != "" {
		t.Fatal("pick")
	}
	if indexOf(ids, "2") != 1 || indexOf(ids, "x") != -1 {
		t.Fatal("indexOf")
	}
}
