package ui

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
)

// usableFontFile : fichier de police que Fyne sait charger (TrueType ou
// OpenType simple ; pas de collection .ttc).
func usableFontFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ttf", ".otf":
		return true
	}
	return false
}

// sortFamilies trie des noms de polices sans tenir compte de la casse.
func sortFamilies(f []string) {
	slices.SortFunc(f, func(a, b string) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a), strings.ToLower(b)), cmp.Compare(a, b))
	})
}
