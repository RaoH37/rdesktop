//go:build windows || darwin

package ui

import (
	"os"
	"path/filepath"
)

// knownFont : famille et noms de ses fichiers normal et gras.
type knownFont struct{ family, regular, bold string }

// systemFontFamilies : familles de knownFonts présentes sur le poste.
func systemFontFamilies() []string {
	var out []string
	for _, f := range knownFonts {
		if r, _ := familyFontFiles(f.family); r != "" {
			out = append(out, f.family)
		}
	}
	sortFamilies(out)
	return out
}

// familyFontFiles : fichiers normal et gras d'une famille connue ("" si
// absente ; gras absent : le normal).
func familyFontFiles(family string) (regular, bold string) {
	for _, f := range knownFonts {
		if f.family != family {
			continue
		}
		for _, dir := range fontDirs() {
			r := filepath.Join(dir, f.regular)
			if _, err := os.Stat(r); err != nil {
				continue
			}
			b := filepath.Join(dir, f.bold)
			if _, err := os.Stat(b); err != nil {
				b = r
			}
			return r, b
		}
	}
	return "", ""
}
