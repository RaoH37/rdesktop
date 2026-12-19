package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// accountHeader : bloc du compte connecté, en tête de la colonne des
// dossiers (icône et adresse). Ce n'est pas un nœud de l'arbre : pas de
// dépliage. Clic droit : onMenu, à la position du clic.
type accountHeader struct {
	widget.BaseWidget
	name   *widget.Label
	onMenu func(pos fyne.Position)
}

func newAccountHeader(email string, onMenu func(pos fyne.Position)) *accountHeader {
	a := &accountHeader{name: widget.NewLabelWithStyle(email, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}), onMenu: onMenu}
	a.name.Truncation = fyne.TextTruncateEllipsis
	a.ExtendBaseWidget(a)
	return a
}

func (a *accountHeader) TappedSecondary(ev *fyne.PointEvent) {
	if a.onMenu != nil {
		a.onMenu(ev.AbsolutePosition)
	}
}

func (a *accountHeader) CreateRenderer() fyne.WidgetRenderer {
	bg := canvas.NewRectangle(theme.Color(theme.ColorNameButton))
	bg.CornerRadius = theme.InputRadiusSize()
	row := container.NewBorder(nil, nil, widget.NewIcon(theme.AccountIcon()), nil, a.name)
	return widget.NewSimpleRenderer(container.NewStack(bg, container.NewPadded(row)))
}
