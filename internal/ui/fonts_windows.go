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

// knownFonts : polices courantes de Windows (fichiers normal, gras) ; ne
// sont proposées que celles présentes sur le poste.
var knownFonts = []knownFont{
	{"Segoe UI", "segoeui.ttf", "segoeuib.ttf"},
	{"Arial", "arial.ttf", "arialbd.ttf"},
	{"Calibri", "calibri.ttf", "calibrib.ttf"},
	{"Candara", "candara.ttf", "candarab.ttf"},
	{"Corbel", "corbel.ttf", "corbelb.ttf"},
	{"Georgia", "georgia.ttf", "georgiab.ttf"},
	{"Tahoma", "tahoma.ttf", "tahomabd.ttf"},
	{"Times New Roman", "times.ttf", "timesbd.ttf"},
	{"Trebuchet MS", "trebuc.ttf", "trebucbd.ttf"},
	{"Verdana", "verdana.ttf", "verdanab.ttf"},
}

func fontDirs() []string { return []string{filepath.Join(os.Getenv("WINDIR"), "Fonts")} }
