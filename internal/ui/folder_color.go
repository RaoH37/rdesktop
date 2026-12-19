package ui

import (
	"image/color"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// Couleurs des dossiers : celles choisies dans Carbonio (appsync.Folder.Color).
//
// Une couleur personnalisée arrive en "#RRGGBB". Sinon, c'est un index de la
// palette standard, 1 à 9 (0 : pas de couleur, l'icône garde la couleur du
// texte). Les valeurs de la palette reprennent celles de l'interface web de
// Carbonio (à comparer sur une vraie instance).
var folderPalette = [...]color.NRGBA{
	1: {R: 0x2b, G: 0x73, B: 0xd2, A: 0xff}, // bleu
	2: {R: 0x29, G: 0xb6, B: 0xf6, A: 0xff}, // cyan
	3: {R: 0x8b, G: 0xc3, B: 0x4a, A: 0xff}, // vert
	4: {R: 0x7e, G: 0x57, B: 0xc2, A: 0xff}, // violet
	5: {R: 0xef, G: 0x53, B: 0x50, A: 0xff}, // rouge
	6: {R: 0xff, G: 0xc1, B: 0x07, A: 0xff}, // jaune
	7: {R: 0xab, G: 0x47, B: 0xbc, A: 0xff}, // rose
	8: {R: 0x82, G: 0x82, B: 0x82, A: 0xff}, // gris
	9: {R: 0xff, G: 0x70, B: 0x43, A: 0xff}, // orange
}

// folderColorPrefix : noms de couleur de thème "folder-color:#rrggbb",
// résolus par appTheme.Color (une icône ne se colore que par un nom de thème).
const folderColorPrefix = "folder-color:"

// parseFolderColor convertit la couleur d'un dossier ; faux sans couleur ou
// si la valeur est inconnue.
func parseFolderColor(s string) (color.NRGBA, bool) {
	if hex, ok := strings.CutPrefix(s, "#"); ok {
		if len(hex) != 6 {
			return color.NRGBA{}, false
		}
		v, err := strconv.ParseUint(hex, 16, 32)
		if err != nil {
			return color.NRGBA{}, false
		}
		return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}, true
	}
	i, err := strconv.Atoi(s)
	if err != nil || i <= 0 || i >= len(folderPalette) {
		return color.NRGBA{}, false
	}
	return folderPalette[i], true
}

// folderColorName : nom de couleur de thème du dossier ; "" sans couleur.
func folderColorName(s string) fyne.ThemeColorName {
	c, ok := parseFolderColor(s)
	if !ok {
		return ""
	}
	return fyne.ThemeColorName(folderColorPrefix + hexColor(c))
}

func hexColor(c color.NRGBA) string {
	const digits = "0123456789abcdef"
	b := []byte{'#', 0, 0, 0, 0, 0, 0}
	for i, v := range []uint8{c.R, c.G, c.B} {
		b[1+2*i], b[2+2*i] = digits[v>>4], digits[v&0xf]
	}
	return string(b)
}

// folderIcon : icône de dossier (ouvert ou fermé), de la couleur du dossier.
func folderIcon(open bool, folderColor string) fyne.Resource {
	res := theme.FolderIcon()
	if open {
		res = theme.FolderOpenIcon()
	}
	if name := folderColorName(folderColor); name != "" {
		return theme.NewColoredResource(res, name)
	}
	return res
}
