package ui

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"

	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// tapLabel : libellé cliquable (curseur main), sans bordure de bouton.
type tapLabel struct {
	widget.Label
	onTap func() // nil : non cliquable
}

func newTapLabel(onTap func()) *tapLabel {
	l := &tapLabel{onTap: onTap}
	l.ExtendBaseWidget(l)
	return l
}

func (l *tapLabel) Tapped(*fyne.PointEvent) {
	if l.onTap != nil {
		l.onTap()
	}
}

func (l *tapLabel) Cursor() desktop.Cursor {
	if l.onTap != nil {
		return desktop.PointerCursor
	}
	return desktop.DefaultCursor
}

// recipientRow : ligne « À » ou « Cc » du lecteur. Repliée, les adresses
// tiennent sur une ligne (tronquée) et le titre donne leur nombre ; un clic
// sur le titre ou sur la liste la déplie : une adresse par ligne.
type recipientRow struct {
	prefix     string
	head, list *tapLabel
	scroll     *container.Scroll // la liste, défilante au-delà de maxOpenLines adresses
	row        *fyne.Container
	addrs      []appsync.Address
	open       bool
	changed    func() // la hauteur de la ligne a changé
}

func newRecipientRow(prefix string, changed func()) *recipientRow {
	r := &recipientRow{prefix: prefix, changed: changed}
	r.head, r.list = newTapLabel(r.toggle), newTapLabel(r.toggle)
	r.list.Truncation = fyne.TextTruncateEllipsis
	r.scroll = container.NewVScroll(r.list)
	r.row = container.NewBorder(nil, nil, container.NewVBox(r.head), nil, r.scroll)
	r.render()
	return r
}

// set affiche as ; reset : nouveau message, la ligne se replie.
func (r *recipientRow) set(as []appsync.Address, reset bool) {
	r.addrs = as
	if reset {
		r.open = false
	}
	r.render()
}

func (r *recipientRow) toggle() {
	if len(r.addrs) < 2 {
		return
	}
	r.open = !r.open
	r.render()
	if r.changed != nil {
		r.changed()
	}
}

func (r *recipientRow) render() {
	head, list := recipientTexts(r.prefix, r.addrs, r.open)
	r.head.SetText(head)
	r.list.SetText(list)
	h := r.list.MinSize().Height
	if n := len(r.addrs); r.open && n > maxOpenLines {
		h = h * maxOpenLines / float32(n)
	}
	r.scroll.SetMinSize(fyne.NewSize(0, h))
	r.scroll.ScrollToTop()
}

// maxOpenLines : au-delà, la liste dépliée défile au lieu de repousser le
// texte du message.
const maxOpenLines = 10

// recipientTexts : titre et liste d'une ligne de destinataires. Titre
// « À (3) : » dès deux adresses ; repliée, les adresses séparées par des
// virgules ; dépliée, une adresse par ligne (retours à la ligne explicites :
// un libellé à retour automatique ne réserve pas sa hauteur).
func recipientTexts(prefix string, as []appsync.Address, open bool) (head, list string) {
	if len(as) < 2 {
		return prefix + " :", addressList(as)
	}
	head = fmt.Sprintf("%s (%d) :", prefix, len(as))
	if !open {
		return head, addressList(as)
	}
	lines := make([]string, len(as))
	for i, a := range as {
		lines[i] = fullAddress(a)
	}
	return head, strings.Join(lines, "\n")
}
