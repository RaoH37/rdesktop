package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// flowLayout range les objets en ligne, passe à la ligne quand la largeur
// manque. Sa hauteur minimale dépend de la largeur reçue à la dernière mise
// en page ; quand celle-ci change le nombre de lignes, onHeight est appelé
// pour que le parent refasse sa mise en page (layout.NewRowWrapLayout, lui,
// garde la hauteur de sa première mise en page).
type flowLayout struct {
	width    float32 // largeur de la dernière mise en page (0 : inconnue)
	onHeight func()
}

// rows : nombre de lignes et hauteur d'une ligne pour la largeur width
// (width <= 0 : une ligne par objet, la largeur n'étant pas encore connue).
func (l *flowLayout) rows(objects []fyne.CanvasObject, width float32) (n int, rowH float32) {
	pad := theme.Padding()
	x := float32(0)
	for _, o := range objects {
		if !o.Visible() {
			continue
		}
		s := o.MinSize()
		rowH = max(rowH, s.Height)
		if n == 0 || width <= 0 || x+s.Width > width {
			n++
			x = 0
		}
		x += s.Width + pad
	}
	return n, rowH
}

func (l *flowLayout) height(objects []fyne.CanvasObject, width float32) float32 {
	n, rowH := l.rows(objects, width)
	if n == 0 {
		return 0
	}
	return float32(n)*rowH + float32(n-1)*theme.Padding()
}

func (l *flowLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	var w float32
	for _, o := range objects {
		if o.Visible() {
			w = max(w, o.MinSize().Width)
		}
	}
	return fyne.NewSize(w, l.height(objects, l.width))
}

func (l *flowLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	before := l.height(objects, l.width)
	l.width = size.Width
	_, rowH := l.rows(objects, size.Width)
	pad := theme.Padding()
	var pos fyne.Position
	first := true
	for _, o := range objects {
		if !o.Visible() {
			continue
		}
		s := o.MinSize()
		if !first && pos.X+s.Width > size.Width {
			pos = fyne.NewPos(0, pos.Y+rowH+pad)
		}
		first = false
		o.Resize(fyne.NewSize(min(s.Width, size.Width), rowH))
		o.Move(pos)
		pos.X += s.Width + pad
	}
	if l.onHeight != nil && l.height(objects, size.Width) != before {
		l.onHeight()
	}
}
