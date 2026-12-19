package ui

import (
	"context"
	"fmt"
	"time"

	appsync "github.com/RaoH37/rdesktop/internal/sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// askTag : petite fenêtre « Nouveau tag » (clic droit sur le titre Tags),
// ou « Modifier le tag » si edit n'est pas nil (clic droit sur un tag) : nom
// et couleur. Comme askSubfolder, elle reste ouverte en cas d'erreur.
// La création demande le serveur ; la modification est faite tout de suite
// dans la base, puis envoyée.
func (h *homeScreen) askTag(edit *appsync.Tag) {
	c, sess := h.c, h.sess

	name := widget.NewEntry()
	name.SetPlaceHolder("Nom du tag")
	chosen := ""
	title, action := "Nouveau tag", "Créer"
	if edit != nil {
		name.SetText(edit.Name)
		chosen = edit.Color
		title, action = "Modifier le tag", "Enregistrer"
	}
	swatches := container.NewHBox()
	var setSwatches func()
	setSwatches = func() {
		values := []string{""}
		for i := 1; i < len(folderPalette); i++ {
			values = append(values, fmt.Sprint(i))
		}
		if edit != nil && len(edit.Color) > 0 && edit.Color[0] == '#' {
			values = append(values, edit.Color) // couleur personnalisée du tag
		}
		objs := make([]fyne.CanvasObject, 0, len(values))
		for _, val := range values {
			objs = append(objs, newSwatch(val, val == chosen, func() {
				chosen = val
				setSwatches()
			}))
		}
		swatches.Objects = objs
		swatches.Refresh()
	}
	setSwatches()
	status := widget.NewLabelWithStyle("", fyne.TextAlignCenter, fyne.TextStyle{})
	status.Hide()
	activity := widget.NewActivity()
	activity.Hide()

	var d *dialog.CustomDialog
	var create, cancel *widget.Button
	setBusy := func(busy bool) {
		for _, w := range []fyne.Disableable{name, create, cancel} {
			if busy {
				w.Disable()
			} else {
				w.Enable()
			}
		}
		if busy {
			activity.Show()
			activity.Start()
		} else {
			activity.Stop()
			activity.Hide()
		}
		if !busy && name.Text == "" {
			create.Disable()
		}
	}
	submit := func() {
		if name.Text == "" || create.Disabled() {
			return
		}
		setBusy(true)
		status.Hide()
		color := chosen
		background(30*time.Second,
			func(ctx context.Context) (string, error) {
				if edit != nil {
					return edit.ID, sess.UpdateTag(ctx, edit.ID, name.Text, color)
				}
				return sess.CreateTag(ctx, name.Text, color)
			},
			func(_ string, err error) {
				if c.sess != sess {
					return
				}
				setBusy(false)
				if err != nil {
					status.SetText(userMessage(err))
					status.Show()
					c.win.Canvas().Focus(name)
					return
				}
				d.Hide()
				h.reloadTags()
			})
	}

	create = widget.NewButton(action, submit)
	create.Importance = widget.HighImportance
	if name.Text == "" {
		create.Disable()
	}
	cancel = widget.NewButton("Annuler", func() { d.Hide() })
	name.OnChanged = func(s string) {
		if s == "" {
			create.Disable()
		} else {
			create.Enable()
		}
	}
	name.OnSubmitted = func(string) { submit() }

	content := container.New(&evenColumn{gap: evenGap},
		name,
		container.NewCenter(swatches),
		status,
		container.NewCenter(container.NewHBox(activity, cancel, create)),
	)
	d = dialog.NewCustomWithoutButtons(title, content, c.win)
	d.Resize(fyne.NewSize(380, 0))
	d.Show()
	c.win.Canvas().Focus(name)
}
