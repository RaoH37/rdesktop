package ui

// Fenêtre de démonstration des composants (menu Aide > Démo des composants).
// Elle sert de référence pour les composants maison : thème, tooltip,
// drag'n'drop, menu contextuel.

import (
	"fmt"
	"image/color"
	"strconv"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// showDemo ouvre la fenêtre de démonstration.
func showDemo(a fyne.App, th *appTheme) {
	w := a.NewWindow("Démo des composants")
	w.Resize(fyne.NewSize(760, 560))
	w.SetContent(buildDemo(w, th))
	w.Show()
}

func buildDemo(w fyne.Window, th *appTheme) fyne.CanvasObject {
	ov := newOverlay()

	header := widget.NewLabel("Police : " + th.fontName())

	// ── Point 2 : un bouton ──
	clicks := 0
	clickLabel := widget.NewLabel("0 clic")
	button := widget.NewButton("Cliquez-moi", func() {
		clicks++
		clickLabel.SetText(strconv.Itoa(clicks) + " clic(s)")
	})
	button.Importance = widget.HighImportance // couleur Primary du thème

	// ── Point 3 : une modale (dialog custom) ──
	greeting := widget.NewLabel("")
	modalBtn := widget.NewButton("Ouvrir la modale", func() {
		entry := widget.NewEntry()
		entry.SetPlaceHolder("Votre nom")
		d := dialog.NewCustomConfirm("Modale personnalisée", "Valider", "Annuler",
			container.NewVBox(widget.NewLabel("Comment vous appelez-vous ?"), entry),
			func(ok bool) {
				if ok {
					greeting.SetText("Bonjour " + entry.Text)
				}
			}, w)
		d.Resize(fyne.NewSize(380, 0)) // hauteur 0 => hauteur minimale
		d.Show()
		w.Canvas().Focus(entry)
	})

	// ── Point 4 : tooltip ──
	tipBtn := newTooltipButton("Survolez-moi", "Ceci est un tooltip maison", ov, nil)

	// ── Point 5b + 6 : zones de drag'n'drop, menu contextuel sur les éléments ──
	m := &dragManager{ov: ov}
	zoneA := m.newZone("Zone A")
	zoneB := m.newZone("Zone B")
	for i := 1; i <= 3; i++ {
		m.addItem(zoneA, fmt.Sprintf("Élément %d", i))
	}

	// ── Point 5a : dépôt de fichiers depuis le système ──
	// Callback au niveau de la fenêtre : on reçoit la position et les URI.
	// Chaque fichier déposé devient un élément de la zone survolée (A par défaut).
	dropInfo := widget.NewLabel("Déposez des fichiers dans la fenêtre…")
	w.SetOnDropped(func(pos fyne.Position, uris []fyne.URI) {
		target := m.zoneAt(pos)
		if target == nil {
			target = zoneA
		}
		for _, u := range uris {
			m.addItem(target, "📄 "+u.Name())
		}
		dropInfo.SetText(fmt.Sprintf("%d fichier(s) déposé(s) dans « %s »", len(uris), target.Title))
	})

	form := widget.NewForm(
		widget.NewFormItem("2. Bouton", container.NewHBox(button, clickLabel)),
		widget.NewFormItem("3. Modale", container.NewHBox(modalBtn, greeting)),
		widget.NewFormItem("4. Tooltip", container.NewHBox(tipBtn)),
	)

	dnd := container.NewBorder(
		container.NewVBox(
			widget.NewLabelWithStyle("5–6. Glisser-déposer · clic droit sur un élément", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
			dropInfo,
		),
		nil, nil, nil,
		container.NewGridWithColumns(2, zoneA.root, zoneB.root),
	)

	main := container.NewBorder(
		container.NewVBox(header, widget.NewSeparator(), form, widget.NewSeparator()),
		nil, nil, nil,
		dnd,
	)

	// La couche overlay est empilée au-dessus du contenu.
	return container.NewStack(main, ov.layer)
}

func withAlpha(c color.Color, a uint8) color.Color {
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	n.A = a
	return n
}
