package ui

import (
	"slices"
	"testing"
)

func TestMsgSelection(t *testing.T) {
	order := []string{"a", "b", "c", "d", "e"}
	var s msgSelection
	check := func(step string, want []string, current string) {
		t.Helper()
		if got := s.list(order); !slices.Equal(got, want) || s.current != current {
			t.Fatalf("%s : %q (courant %q), attendu %q (courant %q)", step, got, s.current, want, current)
		}
	}

	s.click(order, "b", false, false)
	check("clic", []string{"b"}, "b")
	s.click(order, "d", false, true)
	check("Maj+clic", []string{"b", "c", "d"}, "d")
	s.click(order, "a", false, true) // même ancre (b), autre sens : remplace
	check("Maj+clic vers le haut", []string{"a", "b"}, "a")
	s.click(order, "e", true, false)
	check("Ctrl+clic ajoute", []string{"a", "b", "e"}, "e")
	s.click(order, "e", true, false)
	check("Ctrl+clic retire le courant", []string{"a", "b"}, "a")
	s.click(order, "d", true, false) // ancre = d
	s.click(order, "e", true, true)
	check("Ctrl+Maj+clic ajoute la plage", []string{"a", "b", "d", "e"}, "e")
	s.click(order, "c", false, false)
	check("clic simple : un seul", []string{"c"}, "c")

	// Messages partis de la liste (déplacés).
	s.click(order, "d", true, false)
	s.prune([]string{"a", "b", "c", "e"})
	check("prune", []string{"c"}, "c")
	s.prune([]string{"a"})
	if s.len() != 0 || s.current != "" || s.has("c") {
		t.Fatalf("tout parti : %+v", s)
	}
	// Maj+clic sans ancre : clic simple.
	s.click(order, "b", false, true)
	check("Maj+clic sans ancre", []string{"b"}, "b")
}

func TestMsgSelectionStep(t *testing.T) {
	order := []string{"a", "b", "c"}
	var s msgSelection
	if got := s.step(nil, 1); got != "" {
		t.Fatalf("liste vide : %q", got)
	}
	if got := s.step(order, -1); got != "a" {
		t.Fatalf("sans courant : %q", got)
	}
	s.only("b")
	if s.step(order, 1) != "c" || s.step(order, -1) != "a" {
		t.Fatal("suivant / précédent")
	}
	s.only("c")
	if s.step(order, 1) != "c" {
		t.Fatal("dernier : on reste")
	}
	s.only("a")
	if s.step(order, -1) != "a" {
		t.Fatal("premier : on reste")
	}
	// Maj+flèche : la plage part de l'ancre et suit le courant.
	s.click(order, s.step(order, 1), false, true)
	s.click(order, s.step(order, 1), false, true)
	if got := s.list(order); !slices.Equal(got, order) || s.current != "c" {
		t.Fatalf("Maj+bas ×2 : %v, courant %q", got, s.current)
	}
	s.click(order, s.step(order, -1), false, true)
	if got := s.list(order); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("Maj+haut : %v", got)
	}
}
