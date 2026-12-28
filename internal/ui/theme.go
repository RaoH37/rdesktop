package ui

// Thème de l'application : palette (sombre, claire ou fort contraste),
// police et taille du texte, réglés dans Paramètres > Interface (voir
// screen_settings.go) et enregistrés dans les préférences de app.db.
//
// Un thème Fyne est une simple implémentation de fyne.Theme (4 méthodes).
// On surcharge ce qui nous intéresse et on délègue le reste au thème par défaut.

import (
	"image/color"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// Thèmes proposés (valeur de la préférence PrefUITheme).
const (
	themeDark     = "dark"
	themeLight    = "light"
	themeContrast = "contrast"
)

// palette : couleurs d'un thème.
type palette struct {
	background, surface, input, overlay color.NRGBA
	foreground, muted                   color.NRGBA
	primary, onPrimary, selection       color.NRGBA
	hover, separator, border            color.NRGBA
	variant                             fyne.ThemeVariant // pour les couleurs non surchargées
}

func rgb(r, g, b uint8) color.NRGBA { return color.NRGBA{R: r, G: g, B: b, A: 0xff} }

var palettes = map[string]palette{
	themeDark: {
		background: rgb(0x1f, 0x24, 0x30), surface: rgb(0x2d, 0x35, 0x46),
		input: rgb(0x26, 0x2d, 0x3b), overlay: rgb(0x2a, 0x31, 0x40),
		foreground: rgb(0xe6, 0xe9, 0xef), muted: rgb(0x8a, 0x93, 0xa6),
		primary: rgb(0xf2, 0x8c, 0x38), onPrimary: rgb(0x1f, 0x24, 0x30), // orange
		selection: color.NRGBA{R: 0xf2, G: 0x8c, B: 0x38, A: 0x55},
		hover:     rgb(0x3a, 0x44, 0x58), separator: rgb(0x3a, 0x42, 0x52),
		border:  rgb(0x6a, 0x74, 0x88), // bords de champs, radios, cases
		variant: theme.VariantDark,
	},
	themeLight: {
		background: rgb(0xf5, 0xf6, 0xf8), surface: rgb(0xe3, 0xe6, 0xeb),
		input: rgb(0xff, 0xff, 0xff), overlay: rgb(0xff, 0xff, 0xff),
		foreground: rgb(0x1f, 0x24, 0x30), muted: rgb(0x6b, 0x72, 0x80),
		primary: rgb(0xc8, 0x62, 0x12), onPrimary: rgb(0xff, 0xff, 0xff), // orange plus foncé : lisible sur fond clair
		selection: color.NRGBA{R: 0xf2, G: 0x8c, B: 0x38, A: 0x40},
		hover:     rgb(0xd5, 0xda, 0xe2), separator: rgb(0xd0, 0xd4, 0xdb),
		border:  rgb(0x8a, 0x92, 0x9f),
		variant: theme.VariantLight,
	},
	themeContrast: {
		background: rgb(0x00, 0x00, 0x00), surface: rgb(0x1a, 0x1a, 0x1a),
		input: rgb(0x00, 0x00, 0x00), overlay: rgb(0x0d, 0x0d, 0x0d),
		foreground: rgb(0xff, 0xff, 0xff), muted: rgb(0xcc, 0xcc, 0xcc),
		primary: rgb(0xff, 0xd6, 0x0a), onPrimary: rgb(0x00, 0x00, 0x00), // jaune
		selection: color.NRGBA{R: 0xff, G: 0xd6, B: 0x0a, A: 0x66},
		hover:     rgb(0x40, 0x40, 0x40), separator: rgb(0xbf, 0xbf, 0xbf),
		border:  rgb(0xff, 0xff, 0xff),
		variant: theme.VariantDark,
	},
}

// Taille du texte : défaut et bornes proposées (défaut Fyne : 14).
const (
	defaultTextSize = 15
	minTextSize     = 10
	maxTextSize     = 24
)

// Police : fontSystem = police d'interface du système, fontBuiltin = police
// intégrée de Fyne, sinon nom d'une famille installée (systemFontFamilies).
const (
	fontSystem  = ""
	fontBuiltin = "@fyne"
)

// uiSettings : réglages d'interface enregistrés.
type uiSettings struct {
	Theme    string // themeDark, themeLight, themeContrast
	Font     string // fontSystem, fontBuiltin ou nom de famille
	TextSize int
}

func defaultUISettings() uiSettings {
	return uiSettings{Theme: themeDark, Font: fontSystem, TextSize: defaultTextSize}
}

// normalize remplace les valeurs inconnues par celles par défaut.
func (s uiSettings) normalize() uiSettings {
	if _, ok := palettes[s.Theme]; !ok {
		s.Theme = themeDark
	}
	if s.TextSize < minTextSize || s.TextSize > maxTextSize {
		s.TextSize = defaultTextSize
	}
	return s
}

type appTheme struct {
	settings            uiSettings
	pal                 palette
	regular, bold, mono fyne.Resource // nil => police par défaut de Fyne
}

var _ fyne.Theme = (*appTheme)(nil)

// hasBold : la police a un vrai gras (faux si le gras a dû reprendre la
// police normale, cas d'une police variable).
func (t *appTheme) hasBold() bool {
	return t.regular == nil || t.bold != t.regular
}

// themeHasBold : le thème de l'appli rend le gras (vrai pour un autre thème,
// comme celui des tests).
func themeHasBold() bool {
	app := fyne.CurrentApp()
	if app == nil {
		return true
	}
	if t, ok := app.Settings().Theme().(*appTheme); ok {
		return t.hasBold()
	}
	return true
}

// newAppTheme construit le thème de s et charge ses polices (fichiers
// système, voir fonts_*.go : peut lancer fc-match, donc hors du thread UI
// après le démarrage). Police introuvable : la police intégrée à Fyne prend
// le relais, l'appli reste autonome quel que soit le poste.
func newAppTheme(s uiSettings) *appTheme {
	s = s.normalize()
	t := &appTheme{settings: s, pal: palettes[s.Theme]}
	_, _, monoPath := systemFontFiles()
	t.mono = loadFont(monoPath)

	var regularPath, boldPath string
	switch s.Font {
	case fontBuiltin:
	case fontSystem:
		regularPath, boldPath, _ = systemFontFiles()
	default:
		regularPath, boldPath = familyFontFiles(s.Font)
	}
	t.regular = loadFont(regularPath)
	// Une police "variable" (ex. UbuntuSans[wdth,wght].ttf) contient toutes les
	// graisses dans un seul fichier ; Fyne n'en rend que l'instance par défaut.
	// On garde alors la même famille pour le gras plutôt que de mélanger deux polices.
	if boldPath == regularPath || boldPath == "" {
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
	p := &t.pal
	if s, ok := strings.CutPrefix(string(name), folderColorPrefix); ok {
		if c, ok := parseFolderColor(s); ok {
			return c
		}
		return p.foreground
	}
	switch name {
	case theme.ColorNameBackground:
		return p.background
	case theme.ColorNameButton, theme.ColorNameHeaderBackground:
		return p.surface
	case theme.ColorNameInputBackground:
		return p.input
	case theme.ColorNameOverlayBackground, theme.ColorNameMenuBackground:
		return p.overlay
	case theme.ColorNameForeground:
		return p.foreground
	case theme.ColorNamePlaceHolder, theme.ColorNameDisabled:
		return p.muted
	case theme.ColorNamePrimary, theme.ColorNameFocus:
		return p.primary
	case theme.ColorNameForegroundOnPrimary:
		return p.onPrimary
	case theme.ColorNameHover:
		return p.hover
	case theme.ColorNameSelection:
		return p.selection
	case theme.ColorNameSeparator:
		return p.separator
	case theme.ColorNameInputBorder:
		return p.border
	}
	// Tout le reste : thème par défaut, dans la variante du thème choisi.
	return theme.DefaultTheme().Color(name, p.variant)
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
		return float32(t.settings.TextSize)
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
