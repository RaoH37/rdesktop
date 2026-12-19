package ui

import (
	"context"
	"fmt"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// askTag : petite fenêtre « Nouveau tag » (clic droit sur le titre Tags) :
// nom et couleur. Comme askSubfolder, elle reste ouverte en cas d'erreur.
func (h *homeScreen) askTag() {
	c, sess := h.c, h.sess

	name := widget.NewEntry()
	name.SetPlaceHolder("Nom du tag")
	chosen := ""
	swatches := container.NewHBox()
	var setSwatches func()
	setSwatches = func() {
		objs := make([]fyne.CanvasObject, 0, len(folderPalette))
		for i := range len(folderPalette) {
			val := ""
			if i > 0 {
				val = fmt.Sprint(i)
			}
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
			func(ctx context.Context) (string, error) { return sess.CreateTag(ctx, name.Text, color) },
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

	create = widget.NewButton("Créer", submit)
	create.Importance = widget.HighImportance
	create.Disable()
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
	d = dialog.NewCustomWithoutButtons("Nouveau tag", content, c.win)
	d.Resize(fyne.NewSize(380, 0))
	d.Show()
	c.win.Canvas().Focus(name)
}
