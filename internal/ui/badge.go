package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// addressBadge : une adresse dans une pastille arrondie (badge), suivie d'une
// petite loupe ; un clic sur la loupe (elle seule) appelle onSearch. Trop
// étroit, le texte est raccourci par « … ». accent (nil : aucun) colore le
// fond et la bordure (adresses du domaine du compte).
type addressBadge struct {
	widget.BaseWidget
	text     string
	accent   color.Color
	onSearch func()
	icon     *tapIcon
}

func newAddressBadge(text string, accent color.Color, onSearch func()) *addressBadge {
	b := &addressBadge{text: text, accent: accent, onSearch: onSearch}
	b.icon = newTapIcon(theme.SearchIcon(), func() {
		if b.onSearch != nil {
			b.onSearch()
		}
	})
	b.ExtendBaseWidget(b)
	return b
}

// Marges intérieures du badge.
const (
	badgePadX = 8
	badgePadY = 3
	badgeGap  = 4 // entre le texte et la loupe
)

func badgeTextSize() float32 { return theme.TextSize() * 0.9 }

func (b *addressBadge) CreateRenderer() fyne.WidgetRenderer {
	bg := canvas.NewRectangle(color.Transparent)
	bg.StrokeWidth = 1
	text := canvas.NewText(b.text, theme.Color(theme.ColorNameForeground))
	text.TextSize = badgeTextSize()
	r := &badgeRenderer{b: b, bg: bg, text: text}
	r.applyColors()
	return r
}

// applyColors : couleurs du thème courant, ou de l'accent (fond translucide,
// pour que le texte reste lisible en thème clair comme en sombre).
func (r *badgeRenderer) applyColors() {
	r.bg.FillColor = theme.Color(theme.ColorNameInputBackground)
	r.bg.StrokeColor = theme.Color(theme.ColorNameInputBorder)
	if r.b.accent != nil {
		c := color.NRGBAModel.Convert(r.b.accent).(color.NRGBA)
		r.bg.StrokeColor = c
		c.A = 0x55
		r.bg.FillColor = c
	}
	r.text.Color = theme.Color(theme.ColorNameForeground)
}

type badgeRenderer struct {
	b    *addressBadge
	bg   *canvas.Rectangle
	text *canvas.Text
}

func (r *badgeRenderer) iconSize() float32 { return badgeTextSize() + 2 }

func (r *badgeRenderer) MinSize() fyne.Size {
	ts := fyne.MeasureText(r.b.text, badgeTextSize(), fyne.TextStyle{})
	h := max(ts.Height, r.iconSize()) + 2*badgePadY
	return fyne.NewSize(badgePadX+ts.Width+badgeGap+r.iconSize()+badgePadX*0.75, h)
}

func (r *badgeRenderer) Layout(size fyne.Size) {
	r.bg.Resize(size)
	r.bg.CornerRadius = size.Height / 2
	is := r.iconSize()
	avail := size.Width - badgePadX - badgeGap - is - badgePadX*0.75
	r.text.Text = fitText(r.b.text, avail, badgeTextSize())
	// Badge non affiché (taille nulle, voir flowLayout.maxRows) : rien à dessiner.
	r.text.Hidden = size.Width < r.MinSize().Height
	r.b.icon.Hidden = r.text.Hidden
	ts := r.text.MinSize()
	r.text.Move(fyne.NewPos(badgePadX, (size.Height-ts.Height)/2))
	r.text.Resize(ts)
	r.b.icon.Resize(fyne.NewSquareSize(is))
	r.b.icon.Move(fyne.NewPos(size.Width-badgePadX*0.75-is, (size.Height-is)/2))
}

// Refresh relit les couleurs du thème (changement de thème en cours de route).
func (r *badgeRenderer) Refresh() {
	r.applyColors()
	r.text.TextSize = badgeTextSize()
	r.Layout(r.b.Size())
	r.bg.Refresh()
	r.text.Refresh()
	r.b.icon.Refresh()
}

func (r *badgeRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.bg, r.text, r.b.icon}
}

func (r *badgeRenderer) Destroy() {}

// fitText raccourcit s par « … » pour tenir dans width (s entier s'il tient).
func fitText(s string, width, size float32) string {
	measure := func(t string) float32 { return fyne.MeasureText(t, size, fyne.TextStyle{}).Width }
	if measure(s) <= width {
		return s
	}
	runes := []rune(s)
	lo, hi := 0, len(runes) // plus long préfixe qui tient avec « … »
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if measure(string(runes[:mid])+"…") <= width {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return string(runes[:lo]) + "…"
}

// tapIcon : icône cliquable (curseur main).
type tapIcon struct {
	widget.BaseWidget
	res   fyne.Resource
	onTap func()
}

func newTapIcon(res fyne.Resource, onTap func()) *tapIcon {
	i := &tapIcon{res: res, onTap: onTap}
	i.ExtendBaseWidget(i)
	return i
}

func (i *tapIcon) Tapped(*fyne.PointEvent) {
	if i.onTap != nil {
		i.onTap()
	}
}

func (i *tapIcon) Cursor() desktop.Cursor { return desktop.PointerCursor }

func (i *tapIcon) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(widget.NewIcon(i.res))
}
