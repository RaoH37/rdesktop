// Package ui contient l'interface Fyne de l'application.
package ui

import (
	"context"
	"fmt"
	"image/color"
	"strconv"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/store"
)

const appID = "com.example.monapp"

// Run crée l'application, affiche la fenêtre de démonstration et bloque
// jusqu'à sa fermeture.
func Run(st *store.Store, dbPath string) {
	a := app.NewWithID(appID)
	th := newAppTheme()
	a.Settings().SetTheme(th) // point 1 : thème custom appliqué à toute l'appli

	w := a.NewWindow("monapp — démonstration")
	w.Resize(fyne.NewSize(760, 620))
	w.SetContent(buildDemo(w, st, th, dbPath))
	w.ShowAndRun()
}

func buildDemo(w fyne.Window, st *store.Store, th *appTheme, dbPath string) fyne.CanvasObject {
	ctx := context.Background()
	ov := newOverlay()

	// ── Compteur de lancements : lu dans SQLite (incrémenté par main) ──
	launches := "?"
	if v, ok, err := st.GetPref(ctx, store.LaunchCountKey); err != nil {
		launches = "erreur : " + err.Error()
	} else if ok {
		launches = v
	}
	header := container.NewVBox(
		widget.NewLabelWithStyle("Lancements : "+launches, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		widget.NewLabel("Base : "+dbPath),
		widget.NewLabel("Police : "+th.fontName()),
	)

	// ── Point 2 : un bouton ──
	clicks := 0
	clickLabel := widget.NewLabel("0 clic")
	button := widget.NewButton("Cliquez-moi", func() {
		clicks++
		clickLabel.SetText(strconv.Itoa(clicks) + " clic(s)")
	})
	button.Importance = widget.HighImportance // couleur Primary du thème

	// ── Point 3 : une modale (dialog custom) ──
	// Le nom saisi est enregistré dans preferences : écriture UI -> SQLite.
	greeting := widget.NewLabel("")
	if name, ok, _ := st.GetPref(ctx, "user_name"); ok {
		greeting.SetText("Bonjour " + name)
	}
	modalBtn := widget.NewButton("Ouvrir la modale", func() {
		entry := widget.NewEntry()
		entry.SetPlaceHolder("Votre nom")
		if name, ok, _ := st.GetPref(ctx, "user_name"); ok {
			entry.SetText(name)
		}
		content := container.NewVBox(
			widget.NewLabel("Ce nom sera enregistré dans SQLite."),
			entry,
		)
		d := dialog.NewCustomConfirm("Modale personnalisée", "Enregistrer", "Annuler", content,
			func(ok bool) {
				if !ok {
					return
				}
				if err := st.SetPref(ctx, "user_name", entry.Text); err != nil {
					dialog.ShowError(err, w)
					return
				}
				greeting.SetText("Bonjour " + entry.Text)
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
