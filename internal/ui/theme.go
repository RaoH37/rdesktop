package ui

// ── Point 1 : police et couleurs personnalisées ────────────────────────────
//
// Un thème Fyne est une simple implémentation de fyne.Theme (4 méthodes).
// On surcharge ce qui nous intéresse et on délègue le reste au thème par défaut.

import (
	"image/color"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// Palette de l'application (fixe, indépendante du mode clair/sombre du système).
var (
	colBackground = color.NRGBA{R: 0x1f, G: 0x24, B: 0x30, A: 0xff}
	colSurface    = color.NRGBA{R: 0x2d, G: 0x35, B: 0x46, A: 0xff}
	colInput      = color.NRGBA{R: 0x26, G: 0x2d, B: 0x3b, A: 0xff}
	colOverlay    = color.NRGBA{R: 0x2a, G: 0x31, B: 0x40, A: 0xff}
	colForeground = color.NRGBA{R: 0xe6, G: 0xe9, B: 0xef, A: 0xff}
	colMuted      = color.NRGBA{R: 0x8a, G: 0x93, B: 0xa6, A: 0xff}
	colPrimary    = color.NRGBA{R: 0xf2, G: 0x8c, B: 0x38, A: 0xff} // orange
	colHover      = color.NRGBA{R: 0x3a, G: 0x44, B: 0x58, A: 0xff}
	colSeparator  = color.NRGBA{R: 0x3a, G: 0x42, B: 0x52, A: 0xff}
	colBorder     = color.NRGBA{R: 0x6a, G: 0x74, B: 0x88, A: 0xff} // bords de champs, radios, cases
)

type appTheme struct {
	regular, bold, mono fyne.Resource // nil => police par défaut de Fyne
}

var _ fyne.Theme = (*appTheme)(nil)

// newAppTheme charge les polices système (voir fonts_*.go). Si elles sont
// introuvables, le thème retombe sur la police intégrée à Fyne : l'appli
// reste autonome quel que soit le poste.
func newAppTheme() *appTheme {
	regularPath, boldPath, monoPath := systemFontFiles()
	t := &appTheme{
		regular: loadFont(regularPath),
		mono:    loadFont(monoPath),
	}
	// Une police "variable" (ex. UbuntuSans[wdth,wght].ttf) contient toutes les
	// graisses dans un seul fichier ; Fyne n'en rend que l'instance par défaut.
	// On garde alors la même famille pour le gras plutôt que de mélanger deux polices.
	if boldPath == regularPath {
		t.bold = t.regular
	} else {
		t.bold = loadFont(boldPath)
	}
	return t
}

func loadFont(path string) fyne.Resource {
	if path == "" {
		return nil
	}
	res, err := fyne.LoadResourceFromPath(path)
	if err != nil {
		fyne.LogError("chargement de la police "+path, err)
		return nil
	}
	return res
}

func (t *appTheme) Color(name fyne.ThemeColorName, _ fyne.ThemeVariant) color.Color {
	if s, ok := strings.CutPrefix(string(name), folderColorPrefix); ok {
		if c, ok := parseFolderColor(s); ok {
			return c
		}
		return colForeground
	}
	switch name {
	case theme.ColorNameBackground:
		return colBackground
	case theme.ColorNameButton, theme.ColorNameHeaderBackground:
		return colSurface
	case theme.ColorNameInputBackground:
		return colInput
	case theme.ColorNameOverlayBackground, theme.ColorNameMenuBackground:
		return colOverlay
	case theme.ColorNameForeground:
		return colForeground
	case theme.ColorNamePlaceHolder, theme.ColorNameDisabled:
		return colMuted
	case theme.ColorNamePrimary, theme.ColorNameFocus:
		return colPrimary
	case theme.ColorNameForegroundOnPrimary:
		return colBackground
	case theme.ColorNameHover:
		return colHover
	case theme.ColorNameSelection:
		return color.NRGBA{R: 0xf2, G: 0x8c, B: 0x38, A: 0x55}
	case theme.ColorNameSeparator:
		return colSeparator
	case theme.ColorNameInputBorder:
		return colBorder
	}
	// Tout le reste : thème par défaut, variante sombre pour rester cohérent.
	return theme.DefaultTheme().Color(name, theme.VariantDark)
}

func (t *appTheme) Font(s fyne.TextStyle) fyne.Resource {
	switch {
	case s.Symbol:
		// police de symboles : on garde celle de Fyne
	case s.Monospace && t.mono != nil:
		return t.mono
	case s.Bold && t.bold != nil:
		return t.bold
	case !s.Monospace && t.regular != nil:
		return t.regular
	}
	return theme.DefaultTheme().Font(s)
}

func (t *appTheme) Icon(name fyne.ThemeIconName) fyne.Resource {
	return theme.DefaultTheme().Icon(name)
}

func (t *appTheme) Size(name fyne.ThemeSizeName) float32 {
	if name == theme.SizeNameText {
		return 15 // défaut Fyne : 14
	}
	return theme.DefaultTheme().Size(name)
}

// fontName sert à afficher dans la fenêtre quelle police est utilisée.
func (t *appTheme) fontName() string {
	if t.regular == nil {
		return "police intégrée Fyne (police système introuvable)"
	}
	return t.regular.Name()
}
