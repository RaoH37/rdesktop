package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// sectionHeader : bloc de titre de la colonne des dossiers (compte connecté
// en tête, puis « Tags »). Ce n'est pas un nœud de l'arbre : pas de dépliage.
// Clic droit : onMenu, à la position du clic. action : élément facultatif
// ferré à droite (bouton « + » de la section « Recherche »).
type sectionHeader struct {
	widget.BaseWidget
	icon   fyne.Resource
	name   *widget.Label
	onMenu func(pos fyne.Position)
	action fyne.CanvasObject
}

func newSectionHeader(icon fyne.Resource, text string, onMenu func(pos fyne.Position)) *sectionHeader {
	a := &sectionHeader{icon: icon, onMenu: onMenu,
		name: widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})}
	a.name.Truncation = fyne.TextTruncateEllipsis
	a.ExtendBaseWidget(a)
	return a
}

// withAction ajoute obj à droite du titre ; à appeler avant le premier affichage.
func (a *sectionHeader) withAction(obj fyne.CanvasObject) *sectionHeader {
	a.action = obj
	return a
}

func (a *sectionHeader) TappedSecondary(ev *fyne.PointEvent) {
	if a.onMenu != nil {
		a.onMenu(ev.AbsolutePosition)
	}
}

func (a *sectionHeader) CreateRenderer() fyne.WidgetRenderer {
	bg := canvas.NewRectangle(theme.Color(theme.ColorNameButton))
	bg.CornerRadius = theme.InputRadiusSize()
	row := container.NewBorder(nil, nil, widget.NewIcon(a.icon), a.action, a.name)
	return &sectionHeaderRenderer{WidgetRenderer: widget.NewSimpleRenderer(container.NewStack(bg, container.NewPadded(row))), bg: bg}
}

// sectionHeaderRenderer reprend la couleur du fond à chaque Refresh
// (changement de thème).
type sectionHeaderRenderer struct {
	fyne.WidgetRenderer
	bg *canvas.Rectangle
}

func (r *sectionHeaderRenderer) Refresh() {
	r.bg.FillColor = theme.Color(theme.ColorNameButton)
	r.bg.CornerRadius = theme.InputRadiusSize()
	r.WidgetRenderer.Refresh()
}
