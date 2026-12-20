package ui

// ── Point 4 : tooltip ──────────────────────────────────────────────────────
//
// Fyne v2 n'a pas de tooltip natif (ils existent dans le dépôt séparé
// fyne-x, qu'on n'ajoute pas). On étend donc widget.Button : on intercepte
// MouseIn/MouseOut (interface desktop.Hoverable), on attend un court délai
// puis on dessine une bulle dans la couche overlay.

import (
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

const tooltipDelay = 500 * time.Millisecond

// TooltipButton est un bouton standard qui affiche une bulle au survol.
type TooltipButton struct {
	widget.Button
	Tip string

	ov     *overlay
	mouse  fyne.Position     // dernière position absolue du pointeur
	bubble fyne.CanvasObject // bulle affichée, ou nil
	timer  *time.Timer
	gen    int // incrémenté à chaque masquage : invalide un timer déjà parti
}

func newTooltipButton(label, tip string, ov *overlay, tapped func()) *TooltipButton {
	b := &TooltipButton{Tip: tip, ov: ov}
	b.Text = label
	b.OnTapped = tapped
	b.ExtendBaseWidget(b) // indispensable quand on étend un widget Fyne
	return b
}

func (b *TooltipButton) MouseIn(e *desktop.MouseEvent) {
	b.Button.MouseIn(e) // garde l'effet de survol du bouton
	b.mouse = e.AbsolutePosition
	b.hide()
	gen := b.gen
	// Le timer tourne dans une autre goroutine : fyne.Do repasse sur le
	// thread UI, seul autorisé à modifier l'interface.
	b.timer = time.AfterFunc(tooltipDelay, func() {
		fyne.Do(func() {
			if gen == b.gen {
				b.show()
			}
		})
	})
}

func (b *TooltipButton) MouseMoved(e *desktop.MouseEvent) {
	b.Button.MouseMoved(e)
	b.mouse = e.AbsolutePosition
}

func (b *TooltipButton) MouseOut() {
	b.Button.MouseOut()
	b.hide()
}

func (b *TooltipButton) Tapped(e *fyne.PointEvent) {
	b.hide()
	b.Button.Tapped(e)
}

func (b *TooltipButton) show() {
	if b.ov == nil || b.Tip == "" { // sans couche de survol (tests) : pas de bulle
		return
	}
	text := canvas.NewText(b.Tip, theme.Color(theme.ColorNameForeground))
	text.TextSize = theme.TextSize() * 0.9
	pad := fyne.NewSize(8, 4)
	size := text.MinSize().AddWidthHeight(2*pad.Width, 2*pad.Height)

	bg := canvas.NewRectangle(theme.Color(theme.ColorNameOverlayBackground))
	bg.StrokeColor = theme.Color(theme.ColorNamePrimary)
	bg.StrokeWidth = 1
	bg.CornerRadius = 4
	bg.Resize(size)
	text.Move(fyne.NewPos(pad.Width, pad.Height))

	bubble := container.NewWithoutLayout(bg, text)
	bubble.Resize(size)

	// Sous le pointeur, en restant dans la fenêtre.
	pos := b.ov.toLocal(b.mouse).AddXY(12, 20)
	if maxX := b.ov.size().Width - size.Width; pos.X > maxX {
		pos.X = maxX
	}
	bubble.Move(pos)

	b.bubble = bubble
	b.ov.add(bubble)
}

func (b *TooltipButton) hide() {
	b.gen++
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	if b.bubble != nil {
		b.ov.remove(b.bubble)
		b.bubble = nil
	}
}
