//go:build !windows && !darwin

package ui

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// systemFontFiles trouve les fichiers des polices d'interface du système.
// GNOME : gsettings donne le nom de la police ("Ubuntu Sans 11") ;
// fontconfig (fc-match) le traduit en fichier. Sans GNOME, on demande
// simplement à fontconfig sa police "sans-serif" par défaut.
// Chaîne vide si rien n'est trouvé (=> police intégrée Fyne).
func systemFontFiles() (regular, bold, mono string) {
	ui := gnomeFont("font-name", "sans-serif")
	monoFamily := gnomeFont("monospace-font-name", "monospace")
	return fcMatch(ui), fcMatch(ui + ":bold"), fcMatch(monoFamily)
}

func gnomeFont(key, fallback string) string {
	out := run("gsettings", "get", "org.gnome.desktop.interface", key)
	name := strings.Trim(strings.TrimSpace(out), "'")
	// Retire la taille finale : "Ubuntu Sans 11" -> "Ubuntu Sans".
	if i := strings.LastIndexByte(name, ' '); i > 0 {
		if _, err := strconv.ParseFloat(name[i+1:], 64); err == nil {
			name = name[:i]
		}
	}
	if name == "" {
		return fallback
	}
	return name
}

func fcMatch(pattern string) string {
	return strings.TrimSpace(run("fc-match", "--format=%{file}", pattern))
}

// run exécute une commande avec un délai court ; chaîne vide en cas d'échec
// (outil absent, etc.).
func run(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// systemFontFamilies : familles de polices installées utilisables par Fyne
// (fichiers .ttf ou .otf ; pas de .ttc ni de Type 1), triées par nom.
func systemFontFamilies() []string {
	return parseFontList(run("fc-list", "--format=%{family[0]}|%{file}\n"))
}

// parseFontList lit la sortie de fc-list "famille|fichier" par ligne.
func parseFontList(out string) []string {
	seen := map[string]bool{}
	var families []string
	for line := range strings.Lines(out) {
		family, file, ok := strings.Cut(strings.TrimSpace(line), "|")
		if !ok || family == "" || !usableFontFile(file) || seen[family] {
			continue
		}
		seen[family] = true
		families = append(families, family)
	}
	sortFamilies(families)
	return families
}

// familyFontFiles : fichiers normal et gras d'une famille ("" si
// introuvables ou inutilisables).
func familyFontFiles(family string) (regular, bold string) {
	if strings.ContainsAny(family, ":,\\") { // caractères spéciaux d'un motif fontconfig
		return "", ""
	}
	regular, bold = fcMatch(family+":style=Regular"), fcMatch(family+":bold")
	if !usableFontFile(regular) {
		return "", ""
	}
	if !usableFontFile(bold) {
		bold = regular
	}
	return regular, bold
}
