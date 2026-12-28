package ui

import (
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/message"
)

// linkSegments découpe text en texte simple et liens (links : triés, sans
// chevauchement, dans text). Un clic sur un lien appelle open avec son texte
// et son adresse ; il n'ouvre rien lui-même.
func linkSegments(text string, links []message.Link, open func(shown, target string)) []widget.RichTextSegment {
	var segs []widget.RichTextSegment
	plain := func(s string) {
		if s != "" {
			segs = append(segs, &widget.TextSegment{Style: widget.RichTextStyleInline, Text: s})
		}
	}
	at := 0
	for _, l := range links {
		u, err := url.Parse(l.URL)
		if err != nil || l.Start < at || l.End > len(text) || l.Start >= l.End {
			continue
		}
		plain(text[at:l.Start])
		shown, target := text[l.Start:l.End], l.URL
		segs = append(segs, &widget.HyperlinkSegment{Text: shown, URL: u, OnTapped: func() { open(shown, target) }})
		at = l.End
	}
	plain(text[at:])
	return segs
}

// reLooksLikeHost : texte de lien qui ressemble à une adresse (exemple.fr,
// www.exemple.fr/page).
var reLooksLikeHost = regexp.MustCompile(`(?i)^(?:https?://)?(?:[a-z0-9-]+\.)+[a-z]{2,}(?:[:/?#]\S*)?$`)

// linkWarning : le texte du lien a l'air d'une adresse dont le site n'est pas
// celui de la cible (hameçonnage) ; "" sinon.
func linkWarning(shown, target string) string {
	shown = strings.TrimSpace(shown)
	if !reLooksLikeHost.MatchString(shown) {
		return ""
	}
	if !strings.Contains(strings.ToLower(shown), "://") {
		shown = "https://" + shown
	}
	su, err1 := url.Parse(shown)
	tu, err2 := url.Parse(target)
	if err1 != nil || err2 != nil {
		return ""
	}
	sh, th := siteHost(su.Hostname()), siteHost(tu.Hostname())
	if sh == "" || sh == th {
		return ""
	}
	return "Attention : le texte du lien indique « " + su.Hostname() + " »,\nmais il mène à « " + tu.Hostname() + " »."
}

func siteHost(h string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSuffix(h, ".")), "www.")
}

// breakLong coupe s en lignes de width caractères au plus (une adresse n'a
// pas d'espace où passer à la ligne), et l'abrège au-delà de max caractères.
func breakLong(s string, width, max int) string {
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max]) + "…"
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n == width {
			b.WriteByte('\n')
			n = 0
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// confirmLink : clic sur un lien d'un message. L'adresse réelle est affichée
// (et un texte trompeur signalé) avant l'ouverture dans le navigateur.
func (c *controller) confirmLink(shown, target string) {
	u, err := url.Parse(target)
	if err != nil {
		return
	}
	addr := widget.NewLabelWithStyle(breakLong(target, 64, 1000), fyne.TextAlignLeading, fyne.TextStyle{Monospace: true})
	content := container.NewVBox(widget.NewLabel("Ce lien mène à :"), addr)
	if w := linkWarning(shown, target); w != "" {
		warn := widget.NewLabelWithStyle(w, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
		warn.Importance = widget.DangerImportance
		content.Add(warn)
	}
	copyBtn := widget.NewButtonWithIcon("Copier l'adresse", theme.ContentCopyIcon(), nil)
	copyBtn.OnTapped = func() {
		c.app.Clipboard().SetContent(target)
		copyBtn.SetText("Adresse copiée")
	}
	content.Add(container.NewHBox(copyBtn))
	dialog.ShowCustomConfirm("Ouvrir le lien", "Ouvrir dans le navigateur", "Annuler", content, func(ok bool) {
		if !ok {
			return
		}
		if err := c.app.OpenURL(u); err != nil {
			dialog.ShowInformation("Ouvrir le lien", userMessage(err), c.win)
		}
	}, c.win)
}
