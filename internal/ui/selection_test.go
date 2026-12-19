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
