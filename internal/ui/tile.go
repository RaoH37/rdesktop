package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// tileSize : taille d'une tuile de l'écran de choix du compte.
var tileSize = fyne.NewSize(240, 130)

// tile : tuile cliquable (icône, titre, sous-titre), éclaircie au survol.
type tile struct {
	widget.BaseWidget
	icon            fyne.Resource
	title, subtitle string
	onTap           func()
	hovered         bool
}

func newTile(icon fyne.Resource, title, subtitle string, onTap func()) *tile {
	t := &tile{icon: icon, title: title, subtitle: subtitle, onTap: onTap}
	t.ExtendBaseWidget(t)
	return t
}

func (t *tile) Tapped(*fyne.PointEvent) {
	if t.onTap != nil {
		t.onTap()
	}
}

func (t *tile) MouseIn(*desktop.MouseEvent)    { t.hovered = true; t.Refresh() }
func (t *tile) MouseMoved(*desktop.MouseEvent) {}
func (t *tile) MouseOut()                      { t.hovered = false; t.Refresh() }

// Cursor : main au survol, comme un lien.
func (t *tile) Cursor() desktop.Cursor { return desktop.PointerCursor }

func (t *tile) MinSize() fyne.Size { return tileSize }

func (t *tile) CreateRenderer() fyne.WidgetRenderer {
	bg := canvas.NewRectangle(theme.Color(theme.ColorNameButton))
	bg.CornerRadius = theme.InputRadiusSize() * 2

	icon := widget.NewIcon(t.icon)
	title := widget.NewLabelWithStyle(t.title, fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	title.Truncation = fyne.TextTruncateEllipsis
	sub := widget.NewLabelWithStyle(t.subtitle, fyne.TextAlignCenter, fyne.TextStyle{})
	sub.Importance = widget.LowImportance
	sub.Truncation = fyne.TextTruncateEllipsis
	if t.subtitle == "" {
		sub.Hide()
	}
	iconBox := container.New(&fixedSize{size: fyne.NewSquareSize(theme.IconInlineSize() * 2)}, icon)
	// Centrage vertical par des espaceurs : les labels gardent toute la
	// largeur (dans un container.NewCenter, un label tronqué serait réduit
	// à sa taille minimale).
	content := container.NewVBox(layout.NewSpacer(), container.NewCenter(iconBox), title, sub, layout.NewSpacer())
	return &tileRenderer{t: t, bg: bg, objects: []fyne.CanvasObject{bg, container.NewPadded(content)}}
}

type tileRenderer struct {
	t       *tile
	bg      *canvas.Rectangle
	objects []fyne.CanvasObject
}

func (r *tileRenderer) Layout(size fyne.Size) {
	for _, o := range r.objects {
		o.Resize(size)
		o.Move(fyne.NewPos(0, 0))
	}
}

func (r *tileRenderer) MinSize() fyne.Size { return tileSize }

func (r *tileRenderer) Refresh() {
	r.bg.FillColor = theme.Color(theme.ColorNameButton)
	if r.t.hovered {
		r.bg.FillColor = theme.Color(theme.ColorNameHover)
	}
	r.bg.Refresh()
}

func (r *tileRenderer) Objects() []fyne.CanvasObject { return r.objects }
func (r *tileRenderer) Destroy()                     {}

// fixedSize : layout qui impose une taille à son contenu (icône agrandie).
type fixedSize struct{ size fyne.Size }

func (f *fixedSize) MinSize([]fyne.CanvasObject) fyne.Size { return f.size }

func (f *fixedSize) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	for _, o := range objs {
		o.Resize(f.size)
		o.Move(fyne.NewPos((size.Width-f.size.Width)/2, (size.Height-f.size.Height)/2))
	}
}
