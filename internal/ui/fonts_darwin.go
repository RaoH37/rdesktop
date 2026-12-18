//go:build darwin

package ui

// systemFontFiles : la police système de macOS (San Francisco) est livrée en
// .ttc / police variable non exploitable telle quelle par Fyne ; on garde
// donc la police intégrée de Fyne.
func systemFontFiles() (regular, bold, mono string) { return "", "", "" }
