package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// maxSource : taille maximale de la source affichée ; au-delà (grosses
// pièces jointes), seul le début est montré. La grille coûte environ 30 fois
// la taille du texte en mémoire.
const maxSource = 1 << 20

// showSource ouvre, dans une fenêtre à part, le .eml brut du message
// sélectionné (un seul) : en-têtes complets et parties MIME telles que
// reçues, sans rien interpréter.
func (h *homeScreen) showSource() {
	m := h.current()
	if m == nil || h.sel.len() != 1 {
		return
	}
	c, sess, id := h.c, h.sess, m.ID

	grid := widget.NewTextGrid()
	grid.Scroll = fyne.ScrollBoth // défilement virtualisé (lignes affichées seulement)
	status := widget.NewLabel("Chargement…")
	copyBtn := widget.NewButtonWithIcon("Copier", theme.ContentCopyIcon(), nil)
	copyBtn.Disable()

	title := "Source du message"
	if m.Subject != "" {
		title += " — " + m.Subject
	}
	w := c.app.NewWindow(title)
	closeBtn := widget.NewButton("Fermer", w.Close)
	w.SetContent(container.NewBorder(nil,
		container.NewHBox(status, layout.NewSpacer(), copyBtn, closeBtn), nil, nil, grid))
	w.Canvas().SetOnTypedKey(func(ev *fyne.KeyEvent) {
		if ev.Name == fyne.KeyEscape {
			w.Close()
		}
	})
	w.Resize(fyne.NewSize(820, 640))
	w.Show()

	type source struct {
		text      string
		rows      []widget.TextGridRow
		truncated bool
	}
	// Les lignes de la grille sont préparées hors du thread de l'interface.
	background(time.Minute, func(ctx context.Context) (source, error) {
		raw, cut, err := sess.MessageSource(ctx, id, maxSource)
		text := sourceText(raw)
		return source{text, sourceRows(text), cut}, err
	}, func(src source, err error) {
		if err != nil {
			status.SetText(userMessage(err))
			return
		}
		grid.Rows = src.rows
		grid.Refresh()
		status.SetText("")
		if src.truncated {
			status.SetText(fmt.Sprintf("Message long : seuls les %d premiers Mio sont affichés.", maxSource>>20))
		}
		copyBtn.OnTapped = func() { c.app.Clipboard().SetContent(src.text) }
		copyBtn.Enable()
	})
}

// sourceText prépare le .eml pour l'affichage : fins de ligne CRLF ramenées
// à LF, octets qui ne sont pas de l'UTF-8 (parties 8 bits en Latin-1…)
// remplacés par U+FFFD.
func sourceText(raw []byte) string {
	s := strings.ToValidUTF8(string(raw), "�")
	return strings.ReplaceAll(s, "\r\n", "\n")
}

// sourceTabWidth : taquets de tabulation de la source (lignes d'en-tête
// repliées).
const sourceTabWidth = 8

// sourceRows découpe text en lignes de grille ; les tabulations deviennent
// des espaces jusqu'au taquet suivant.
func sourceRows(text string) []widget.TextGridRow {
	lines := strings.Split(text, "\n")
	rows := make([]widget.TextGridRow, len(lines))
	for i, l := range lines {
		cells := make([]widget.TextGridCell, 0, len(l))
		for _, r := range l {
			if r == '\t' {
				for n := sourceTabWidth - len(cells)%sourceTabWidth; n > 0; n-- {
					cells = append(cells, widget.TextGridCell{Rune: ' '})
				}
				continue
			}
			cells = append(cells, widget.TextGridCell{Rune: r})
		}
		rows[i] = widget.TextGridRow{Cells: cells}
	}
	return rows
}
