package ui

// ── Point 5b : drag'n'drop interne + point 6 : menu contextuel ─────────────
//
// Fyne n'a pas d'API de drag'n'drop entre widgets : il fournit seulement
// fyne.Draggable (Dragged à chaque mouvement, DragEnd au relâchement).
// Le reste est à notre charge, et tient en peu de code :
//   1. au premier Dragged, créer un "fantôme" dans la couche overlay ;
//   2. le déplacer à chaque Dragged, en surlignant la zone survolée ;
//   3. au DragEnd, tester quelle DropZone contient le pointeur et y déplacer
//      l'élément.
// Aucun accès aux internes de Fyne : uniquement des API publiques.

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// dragManager connaît les zones de dépôt et la couche overlay.
type dragManager struct {
	ov    *overlay
	zones []*DropZone
}

func (m *dragManager) zoneAt(abs fyne.Position) *DropZone {
	for _, z := range m.zones {
		if contains(z.root, abs) {
			return z
		}
	}
	return nil
}

func (m *dragManager) highlight(active *DropZone) {
	for _, z := range m.zones {
		z.setHighlighted(z == active)
	}
}

// DropZone est une zone qui accueille des DragItem (empilés verticalement).
type DropZone struct {
	Title string
	items *fyne.Container
	bg    *canvas.Rectangle
	root  fyne.CanvasObject
}

func (m *dragManager) newZone(title string) *DropZone {
	z := &DropZone{Title: title, items: container.NewVBox()}
	z.bg = canvas.NewRectangle(theme.Color(theme.ColorNameInputBackground))
	z.bg.CornerRadius = 6
	z.bg.StrokeWidth = 2
	z.setHighlighted(false)

	header := widget.NewLabelWithStyle(title, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	z.root = container.NewStack(z.bg, container.NewPadded(
		container.NewBorder(header, nil, nil, nil, z.items)))
	m.zones = append(m.zones, z)
	return z
}

func (z *DropZone) setHighlighted(on bool) {
	if on {
		z.bg.StrokeColor = theme.Color(theme.ColorNamePrimary)
	} else {
		z.bg.StrokeColor = theme.Color(theme.ColorNameSeparator)
	}
	z.bg.Refresh()
}

// DragItem est un élément déplaçable entre zones, par glisser-déposer ou
// par son menu contextuel (clic droit).
type DragItem struct {
	widget.BaseWidget
	Text string

	m     *dragManager
	zone  *DropZone
	bg    *canvas.Rectangle
	ghost fyne.CanvasObject // non nil pendant un glisser
	grab  fyne.Position     // point de saisie, relatif à l'élément
	mouse fyne.Position     // dernière position absolue du pointeur
}

// Interfaces implémentées (vérifiées à la compilation).
var (
	_ fyne.Draggable         = (*DragItem)(nil)
	_ fyne.SecondaryTappable = (*DragItem)(nil)
	_ desktop.Cursorable     = (*DragItem)(nil)
)

// addItem crée un élément et le place dans la zone z.
func (m *dragManager) addItem(z *DropZone, text string) *DragItem {
	d := &DragItem{Text: text, m: m}
	d.bg = canvas.NewRectangle(theme.Color(theme.ColorNameButton))
	d.bg.CornerRadius = 4
	d.ExtendBaseWidget(d)
	d.moveTo(z)
	return d
}

func (d *DragItem) CreateRenderer() fyne.WidgetRenderer {
	label := widget.NewLabel(d.Text)
	label.Truncation = fyne.TextTruncateEllipsis
	return widget.NewSimpleRenderer(container.NewStack(d.bg, label))
}

// Cursor : curseur "main" au survol, pour signaler que l'élément se déplace.
func (d *DragItem) Cursor() desktop.Cursor { return desktop.PointerCursor }

func (d *DragItem) Dragged(e *fyne.DragEvent) {
	d.mouse = e.AbsolutePosition
	if d.ghost == nil {
		d.grab = e.Position.Subtract(e.Dragged) // point de départ du glisser
		d.ghost = d.makeGhost()
		d.m.ov.add(d.ghost)
		d.bg.FillColor = theme.Color(theme.ColorNameInputBackground) // estompe l'original
		d.bg.Refresh()
	}
	d.ghost.Move(d.m.ov.toLocal(d.mouse.Subtract(d.grab)))
	d.m.highlight(d.m.zoneAt(d.mouse))
}

func (d *DragItem) DragEnd() {
	if d.ghost == nil {
		return
	}
	d.m.ov.remove(d.ghost)
	d.ghost = nil
	d.bg.FillColor = theme.Color(theme.ColorNameButton)
	d.bg.Refresh()
	d.m.highlight(nil)

	if target := d.m.zoneAt(d.mouse); target != nil && target != d.zone {
		d.moveTo(target)
	}
}

// makeGhost dessine une copie semi-transparente de l'élément.
func (d *DragItem) makeGhost() fyne.CanvasObject {
	size := d.Size()
	bg := canvas.NewRectangle(theme.Color(theme.ColorNamePrimary))
	bg.FillColor = withAlpha(bg.FillColor, 0xb0)
	bg.CornerRadius = 4
	bg.Resize(size)

	text := canvas.NewText(d.Text, theme.Color(theme.ColorNameForegroundOnPrimary))
	text.TextSize = theme.TextSize()
	text.Move(fyne.NewPos(theme.InnerPadding(), (size.Height-text.MinSize().Height)/2))

	g := container.NewWithoutLayout(bg, text)
	g.Resize(size)
	return g
}

func (d *DragItem) moveTo(z *DropZone) {
	if d.zone != nil {
		d.zone.items.Remove(d)
	}
	z.items.Add(d)
	d.zone = z
}

func (d *DragItem) remove() {
	if d.zone != nil {
		d.zone.items.Remove(d)
		d.zone = nil
	}
}

// ── Point 6 : menu contextuel sur clic droit ──
// TappedSecondary est appelé par Fyne sur clic droit (ou appui long sur tactile).
func (d *DragItem) TappedSecondary(e *fyne.PointEvent) {
	var items []*fyne.MenuItem
	for _, z := range d.m.zones {
		if z == d.zone {
			continue
		}
		target := z
		items = append(items, fyne.NewMenuItem("Déplacer vers « "+z.Title+" »", func() {
			d.moveTo(target)
		}))
	}
	items = append(items,
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem("Supprimer", d.remove),
	)

	c := fyne.CurrentApp().Driver().CanvasForObject(d)
	widget.ShowPopUpMenuAtPosition(fyne.NewMenu("", items...), c, e.AbsolutePosition)
}
