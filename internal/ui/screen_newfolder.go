package ui

import (
	"context"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// askSubfolder : petite fenêtre « Nouveau sous-dossier » (clic droit sur un
// dossier), ou « Nouveau dossier » à la racine (clic droit sur le compte). Elle reste ouverte en cas d'erreur (nom déjà pris, hors ligne…)
// pour pouvoir corriger ; une fois le dossier créé, il est sélectionné.
func (h *homeScreen) askSubfolder(parentID string) {
	c, sess := h.c, h.sess

	name := widget.NewEntry()
	name.SetPlaceHolder("Nom du dossier")
	title, parentName := "Nouveau sous-dossier", h.folders.name(parentID)
	if parentID == userRootID {
		title, parentName = "Nouveau dossier", sess.Account.Email
	}
	parent := widget.NewLabel("Dans « " + parentName + " »")
	parent.Truncation = fyne.TextTruncateEllipsis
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
		background(30*time.Second,
			func(ctx context.Context) (string, error) { return sess.CreateFolder(ctx, parentID, name.Text) },
			func(id string, err error) {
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
				h.selectNext = id
				h.reload()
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
		parent,
		name,
		status,
		container.NewCenter(container.NewHBox(activity, cancel, create)),
	)
	d = dialog.NewCustomWithoutButtons(title, content, c.win)
	d.Resize(fyne.NewSize(380, 0))
	d.Show()
	c.win.Canvas().Focus(name)
}
