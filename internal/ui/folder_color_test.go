package ui

import (
	"image/color"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

func TestParseFolderColor(t *testing.T) {
	for in, want := range map[string]color.NRGBA{
		"#3366CC": {R: 0x33, G: 0x66, B: 0xcc, A: 0xff},
		"#00aa00": {G: 0xaa, A: 0xff},
		"5":       folderPalette[5],
		"9":       folderPalette[9],
	} {
		if got, ok := parseFolderColor(in); !ok || got != want {
			t.Errorf("%q : %v %v, attendu %v", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "0", "10", "-1", "#12345", "#GGGGGG", "bleu"} {
		if _, ok := parseFolderColor(in); ok {
			t.Errorf("%q : couleur inattendue", in)
		}
	}
}

func TestFolderIconColor(t *testing.T) {
	if folderIcon(false, "") != theme.FolderIcon() || folderIcon(true, "0") != theme.FolderOpenIcon() {
		t.Fatal("sans couleur : icône du thème attendue")
	}
	name := folderColorName("#3366CC")
	if name != fyne.ThemeColorName(folderColorPrefix+"#3366cc") {
		t.Fatalf("nom = %q", name)
	}
	th := &appTheme{}
	if got := th.Color(name, theme.VariantDark); got != (color.NRGBA{R: 0x33, G: 0x66, B: 0xcc, A: 0xff}) {
		t.Fatalf("thème : %v", got)
	}
	if folderIcon(false, "5") == theme.FolderIcon() {
		t.Fatal("avec couleur : icône colorée attendue")
	}
}
