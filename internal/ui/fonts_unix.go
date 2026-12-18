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
