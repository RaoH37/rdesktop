package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/widget"
)

// fakeBoldOffset : décalage du second tracé du faux gras.
const fakeBoldOffset float32 = 1

// boldLabel : label qui peut passer en gras même quand la police du thème n'a
// pas de fichier gras (police variable comme UbuntuSans[wdth,wght].ttf, dont
// Fyne ne rend que la graisse par défaut). Dans ce cas, le texte est tracé une
// seconde fois, décalé d'un pixel vers la droite (faux gras) ; sinon, le vrai
// gras de la police est utilisé.
type boldLabel struct {
	widget.BaseWidget
	label, shadow *widget.Label
}

func newBoldLabel() *boldLabel {
	b := &boldLabel{label: widget.NewLabel(""), shadow: widget.NewLabel("")}
	for _, l := range []*widget.Label{b.label, b.shadow} {
		l.Truncation = fyne.TextTruncateEllipsis
	}
	b.shadow.Hide()
	b.ExtendBaseWidget(b)
	return b
}

// set affiche text, en gras si bold.
func (b *boldLabel) set(text string, bold bool) {
	fake := bold && !themeHasBold()
	b.label.TextStyle.Bold = bold && !fake
	b.shadow.Hidden = !fake
	b.shadow.Text = text
	b.label.SetText(text)
	b.shadow.Refresh()
}

func (b *boldLabel) CreateRenderer() fyne.WidgetRenderer {
	return &boldLabelRenderer{b: b}
}

type boldLabelRenderer struct{ b *boldLabel }

// Layout : les deux labels ont la même largeur (même troncature « … »).
func (r *boldLabelRenderer) Layout(size fyne.Size) {
	s := fyne.NewSize(size.Width-fakeBoldOffset, size.Height)
	r.b.label.Move(fyne.NewPos(0, 0))
	r.b.label.Resize(s)
	r.b.shadow.Move(fyne.NewPos(fakeBoldOffset, 0))
	r.b.shadow.Resize(s)
}

func (r *boldLabelRenderer) MinSize() fyne.Size {
	return r.b.label.MinSize().AddWidthHeight(fakeBoldOffset, 0)
}

func (r *boldLabelRenderer) Refresh() {
	r.b.label.Refresh()
	r.b.shadow.Refresh()
}

func (r *boldLabelRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.b.label, r.b.shadow}
}

func (r *boldLabelRenderer) Destroy() {}
