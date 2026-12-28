package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// menuState résume le menu : libellé → actif (séparateurs ignorés).
func menuState(m *fyne.Menu) (labels []string, enabled map[string]bool) {
	enabled = map[string]bool{}
	for _, it := range m.Items {
		if it.IsSeparator {
			continue
		}
		labels = append(labels, it.Label)
		enabled[it.Label] = !it.Disabled
	}
	return labels, enabled
}

func TestMessageMenu(t *testing.T) {
	h := &homeScreen{headers: []appsync.Header{{ID: "10", Flags: "u"}, {ID: "11", Flags: "f"}}}
	a := &messageActions{h: h}

	h.sel.only("10")
	labels, on := menuState(a.menu())
	want := []string{"Répondre", "Répondre à tous", "Faire suivre", "Marquer comme lu", "Suivre", "Supprimer", "Afficher la source"}
	if len(labels) != len(want) {
		t.Fatalf("menu = %v", labels)
	}
	for i, l := range want {
		if labels[i] != l || !on[l] {
			t.Fatalf("menu = %v, actifs %v", labels, on)
		}
	}

	h.sel.only("11") // lu : propose « non lu »
	if _, on = menuState(a.menu()); !on["Marquer comme non lu"] || !on["Ne plus suivre"] {
		t.Fatalf("message lu et suivi : %v", on)
	}

	// Plusieurs messages : réponse, transfert et source désactivés.
	h.sel.click(h.order(), "10", true, false)
	_, on = menuState(a.menu())
	for _, l := range []string{"Répondre", "Répondre à tous", "Faire suivre", "Afficher la source"} {
		if on[l] {
			t.Fatalf("%q actif avec deux messages", l)
		}
	}
	if !on["Supprimer"] || !on["Suivre"] {
		t.Fatalf("Supprimer ou Suivre inactif avec deux messages : %v", on)
	}
}

func TestMessageRowSecondary(t *testing.T) {
	test.NewTempApp(t)
	var got appsync.Header
	var gotPos fyne.Position
	r := newMessageRow(nil, nil, nil)
	r.onMenu = func(m appsync.Header, pos fyne.Position) { got, gotPos = m, pos }
	r.TappedSecondary(&fyne.PointEvent{AbsolutePosition: fyne.NewPos(5, 6)})
	if got.ID != "" {
		t.Fatal("menu sur une ligne vide")
	}
	r.msg = appsync.Header{ID: "10"}
	r.TappedSecondary(&fyne.PointEvent{AbsolutePosition: fyne.NewPos(5, 6)})
	if got.ID != "10" || gotPos != fyne.NewPos(5, 6) {
		t.Fatalf("menu : %q %v", got.ID, gotPos)
	}
}
