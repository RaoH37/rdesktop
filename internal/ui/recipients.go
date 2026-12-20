package ui

import (
	"fmt"
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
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

// recipientRow : ligne « À » ou « Cc » du lecteur, une adresse par badge
// (loupe : recherche des messages de ou vers cette adresse). Repliée, seuls
// les badges qui tiennent sur une ligne sont affichés et le titre donne le
// nombre d'adresses ; un clic sur le titre (lui seul) la déplie : tous les
// badges, à la ligne.
type recipientRow struct {
	prefix   string
	head     *tapLabel // « À (3) : », seul élément cliquable
	flow     *flowLayout
	badges   *fyne.Container
	scroll   *container.Scroll // nil, sauf dépliée au-delà de maxOpenRows lignes
	area     *fyne.Container   // badges ou scroll, décalés pour s'aligner sur le titre
	row      *fyne.Container
	addrs    []appsync.Address
	open     bool
	changed  func()                // la hauteur de la ligne a changé
	onSearch func(appsync.Address) // loupe d'un badge
	// accent : couleur du badge d'une adresse (nil : aucune), voir
	// messageReader.accent.
	accent func(appsync.Address) color.Color
}

// maxOpenRows : au-delà, la ligne dépliée défile au lieu de repousser le
// texte du message.
const maxOpenRows = 6

func newRecipientRow(prefix string, changed func(), onSearch func(appsync.Address)) *recipientRow {
	r := &recipientRow{prefix: prefix, changed: changed, onSearch: onSearch}
	r.head = newTapLabel(nil)
	r.flow = &flowLayout{maxRows: 1, onHeight: func() {
		// Hors de la mise en page en cours (voir flowLayout).
		fyne.Do(func() {
			r.updateHeight()
			if r.changed != nil {
				r.changed()
			}
		})
	}}
	r.badges = container.New(r.flow)
	r.area = container.NewStack(r.badges)
	r.row = container.NewBorder(nil, nil, container.NewVBox(r.head), nil, r.area)
	r.render()
	return r
}

// set affiche as, ou masque la ligne s'il n'y a aucune adresse ; reset :
// nouveau message, la ligne se replie.
func (r *recipientRow) set(as []appsync.Address, reset bool) {
	r.addrs = as
	if len(as) == 0 {
		r.row.Hide()
	} else {
		r.row.Show()
	}
	if reset {
		r.open = false
	}
	objs := make([]fyne.CanvasObject, len(as))
	for i, a := range as {
		var c color.Color
		if r.accent != nil {
			c = r.accent(a)
		}
		objs[i] = newAddressBadge(fullAddress(a), c, func() {
			if r.onSearch != nil {
				r.onSearch(a)
			}
		})
	}
	r.badges.Objects = objs
	r.render()
}

// foldable : au moins deux adresses (sinon rien à déplier).
func (r *recipientRow) foldable() bool { return len(r.addrs) >= 2 }

func (r *recipientRow) toggle() {
	if !r.foldable() {
		return
	}
	r.open = !r.open
	r.render()
	if r.changed != nil {
		r.changed()
	}
}

func (r *recipientRow) render() {
	r.head.SetText(recipientHead(r.prefix, len(r.addrs)))
	r.head.onTap = nil // curseur main seulement s'il y a quelque chose à déplier
	if r.foldable() {
		r.head.onTap = r.toggle
	}
	r.flow.maxRows = 1
	if r.open {
		r.flow.maxRows = 0
	}
	r.badges.Refresh()
	r.updateHeight()
}

// updateHeight : zone des badges d'après la largeur de la dernière mise en
// page. Dépliée au-delà de maxOpenRows lignes, les badges défilent (un
// container.Scroll mesure au moins 32 px et prend la largeur de son contenu :
// seulement dans ce cas). Les badges, moins hauts qu'un libellé, sont
// décalés pour que leur première ligne soit centrée sur le titre.
func (r *recipientRow) updateHeight() {
	objs := r.badges.Objects
	n, rowH := r.flow.rows(objs, r.flow.width)
	top := max(0, (r.head.MinSize().Height-rowH)/2)
	var content fyne.CanvasObject = r.badges
	r.scroll = nil
	if r.open && n > maxOpenRows {
		r.scroll = container.NewVScroll(r.badges)
		r.scroll.SetMinSize(fyne.NewSize(0, maxOpenRows*rowH+(maxOpenRows-1)*theme.Padding()))
		content = r.scroll
	}
	r.area.Objects = []fyne.CanvasObject{container.New(layout.NewCustomPaddedLayout(top, top, 0, 0), content)}
	r.area.Refresh()
}

// recipientHead : « À : », ou « À (3) : » dès deux adresses.
func recipientHead(prefix string, n int) string {
	if n < 2 {
		return prefix + " :"
	}
	return fmt.Sprintf("%s (%d) :", prefix, n)
}
