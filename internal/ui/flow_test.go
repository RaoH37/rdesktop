package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
)

func TestFlowLayout(t *testing.T) {
	test.NewTempApp(t)
	pad := theme.Padding()
	box := func() fyne.CanvasObject {
		r := canvas.NewRectangle(nil)
		r.SetMinSize(fyne.NewSize(100, 20))
		return r
	}
	objs := []fyne.CanvasObject{box(), box(), box()}
	calls := 0
	l := &flowLayout{onHeight: func() { calls++ }}

	if got := l.MinSize(objs); got != fyne.NewSize(100, 3*20+2*pad) {
		t.Fatalf("largeur inconnue : %v", got)
	}
	l.Layout(objs, fyne.NewSize(250, 0)) // deux par ligne
	if got := l.MinSize(objs).Height; got != 2*20+pad || calls != 1 {
		t.Fatalf("250 : hauteur %v, appels %d", got, calls)
	}
	if objs[1].Position() != fyne.NewPos(100+pad, 0) || objs[2].Position() != fyne.NewPos(0, 20+pad) {
		t.Fatalf("positions : %v %v", objs[1].Position(), objs[2].Position())
	}
	l.Layout(objs, fyne.NewSize(260, 0)) // même nombre de lignes
	if calls != 1 {
		t.Fatalf("hauteur inchangée : %d appels", calls)
	}
	l.Layout(objs, fyne.NewSize(400, 0)) // une ligne
	if got := l.MinSize(objs).Height; got != 20 || calls != 2 {
		t.Fatalf("400 : hauteur %v, appels %d", got, calls)
	}
	objs[0].Hide()
	if got := l.height(objs, 150); got != 2*20+pad {
		t.Fatalf("objet masqué : %v", got)
	}
}

func TestFlowLayoutMaxRows(t *testing.T) {
	test.NewTempApp(t)
	box := func() fyne.CanvasObject {
		r := canvas.NewRectangle(nil)
		r.SetMinSize(fyne.NewSize(100, 20))
		return r
	}
	objs := []fyne.CanvasObject{box(), box(), box()}
	l := &flowLayout{maxRows: 1}
	l.Layout(objs, fyne.NewSize(250, 0))
	if got := l.MinSize(objs).Height; got != 20 {
		t.Fatalf("hauteur : %v", got)
	}
	if objs[1].Size().Width != 100 || !objs[2].Size().IsZero() {
		t.Fatalf("tailles : %v %v", objs[1].Size(), objs[2].Size())
	}
}
