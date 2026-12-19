package ui

import (
	"testing"

	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

func TestServerHost(t *testing.T) {
	for in, want := range map[string]string{
		"https://mail.example.test/service/soap":      "mail.example.test",
		"https://mail.example.test:8443/service/soap": "mail.example.test:8443",
		"pas une url": "pas une url",
	} {
		if got := serverHost(in); got != want {
			t.Errorf("%q : %q, attendu %q", in, got, want)
		}
	}
}

func TestTileTap(t *testing.T) {
	test.NewTempApp(t)
	tapped := 0
	tl := newTile(theme.AccountIcon(), "alice@example.test", "mail.example.test", func() { tapped++ })
	test.Tap(tl)
	if tapped != 1 {
		t.Fatalf("clics = %d", tapped)
	}
}

// Écart constant entre deux éléments à bord visible ; la marge intérieure
// d'un label est déduite ; un élément caché ne prend pas de place.
func TestEvenColumn(t *testing.T) {
	test.NewTempApp(t)
	b1, b2 := widget.NewButton("Un", nil), widget.NewButton("Deux", nil)
	hidden := widget.NewButton("Caché", nil)
	hidden.Hide()
	label := widget.NewLabel("Texte")
	col := container.New(&evenColumn{gap: evenGap}, b1, hidden, b2, label)
	col.Resize(col.MinSize())

	if gap := b2.Position().Y - (b1.Position().Y + b1.Size().Height); gap != evenGap {
		t.Fatalf("écart entre boutons = %v, attendu %v", gap, float32(evenGap))
	}
	pad := textPadding(label)
	if pad <= 0 {
		t.Fatalf("marge du label = %v", pad)
	}
	if gap := label.Position().Y - (b2.Position().Y + b2.Size().Height); gap != evenGap-pad {
		t.Fatalf("écart bouton → label = %v, attendu %v", gap, evenGap-pad)
	}
}
