//go:build windows

package ui

import (
	"os"
	"path/filepath"
)

// systemFontFiles renvoie Segoe UI / Consolas, les polices d'interface de Windows.
func systemFontFiles() (regular, bold, mono string) {
	dir := filepath.Join(os.Getenv("WINDIR"), "Fonts")
	return existing(filepath.Join(dir, "segoeui.ttf")),
		existing(filepath.Join(dir, "segoeuib.ttf")),
		existing(filepath.Join(dir, "consola.ttf"))
}

func existing(path string) string {
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}
