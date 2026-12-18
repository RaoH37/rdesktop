package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
)

// overlay est une couche transparente posée par-dessus tout le contenu de la
// fenêtre (via container.NewStack). On y place des objets en position absolue :
// le tooltip et le "fantôme" du drag'n'drop.
//
// Pourquoi pas un widget.PopUp ? Un PopUp capte la souris : le widget survolé
// recevrait aussitôt MouseOut et le tooltip clignoterait. Ici la couche ne
// contient que des objets canvas (Rectangle, Text) qui n'implémentent aucune
// interface d'événement : Fyne les ignore lors du hit-test, les clics et le
// survol passent donc au contenu situé dessous.
type overlay struct {
	layer *fyne.Container
}

func newOverlay() *overlay {
	return &overlay{layer: container.NewWithoutLayout()}
}

// toLocal convertit une position absolue (relative au canvas) en position
// dans la couche.
func (o *overlay) toLocal(abs fyne.Position) fyne.Position {
	origin := fyne.CurrentApp().Driver().AbsolutePositionForObject(o.layer)
	return abs.Subtract(origin)
}

func (o *overlay) add(obj fyne.CanvasObject)    { o.layer.Add(obj) }
func (o *overlay) remove(obj fyne.CanvasObject) { o.layer.Remove(obj) }
func (o *overlay) size() fyne.Size              { return o.layer.Size() }

// absRect renvoie la position absolue et la taille d'un objet.
func absRect(obj fyne.CanvasObject) (fyne.Position, fyne.Size) {
	return fyne.CurrentApp().Driver().AbsolutePositionForObject(obj), obj.Size()
}

func contains(obj fyne.CanvasObject, abs fyne.Position) bool {
	pos, size := absRect(obj)
	return abs.X >= pos.X && abs.Y >= pos.Y &&
		abs.X < pos.X+size.Width && abs.Y < pos.Y+size.Height
}
