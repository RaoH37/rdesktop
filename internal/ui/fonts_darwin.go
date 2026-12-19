//go:build darwin

package ui

// systemFontFiles : la police système de macOS (San Francisco) est livrée en
// .ttc / police variable non exploitable telle quelle par Fyne ; on garde
// donc la police intégrée de Fyne.
func systemFontFiles() (regular, bold, mono string) { return "", "", "" }

// knownFonts : polices livrées avec macOS en .ttf (fichiers normal, gras) ;
// ne sont proposées que celles présentes sur le poste.
var knownFonts = []knownFont{
	{"Arial", "Arial.ttf", "Arial Bold.ttf"},
	{"Georgia", "Georgia.ttf", "Georgia Bold.ttf"},
	{"Tahoma", "Tahoma.ttf", "Tahoma Bold.ttf"},
	{"Trebuchet MS", "Trebuchet MS.ttf", "Trebuchet MS Bold.ttf"},
	{"Verdana", "Verdana.ttf", "Verdana Bold.ttf"},
}

func fontDirs() []string {
	return []string{"/System/Library/Fonts/Supplemental", "/Library/Fonts"}
}
