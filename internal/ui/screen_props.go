package ui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

// syncIntervalChoices : intervalles proposés dans les propriétés du compte.
var syncIntervalChoices = []time.Duration{
	time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute,
	15 * time.Minute, 30 * time.Minute, time.Hour,
}

// intervalLabel : « 5 min », « 1 h », « 1 h 30 ».
func intervalLabel(d time.Duration) string {
	m := int(d.Round(time.Minute).Minutes())
	switch {
	case m < 60:
		return fmt.Sprintf("%d min", m)
	case m%60 == 0:
		return fmt.Sprintf("%d h", m/60)
	default:
		return fmt.Sprintf("%d h %02d", m/60, m%60)
	}
}

// intervalOptions : choix proposés, avec la valeur actuelle si elle n'en
// fait pas partie, dans l'ordre croissant.
func intervalOptions(current time.Duration) []time.Duration {
	opts := slices.Clone(syncIntervalChoices)
	if !slices.Contains(opts, current) {
		opts = append(opts, current)
		slices.Sort(opts)
	}
	return opts
}

// showProperties : propriétés du compte ouvert (menu Fichier).
func (h *homeScreen) showProperties() {
	c, sess := h.c, h.sess

	opts := intervalOptions(sess.SyncInterval())
	labels := make([]string, len(opts))
	for i, d := range opts {
		labels[i] = intervalLabel(d)
	}
	interval := widget.NewSelect(labels, nil)
	interval.SetSelectedIndex(slices.Index(opts, sess.SyncInterval()))

	deleteModes := []string{"Le mettre à la corbeille", "Le supprimer définitivement"}
	deleteMode := widget.NewRadioGroup(deleteModes, nil)
	deleteMode.Required = true
	deleteMode.SetSelected(deleteModes[0])
	if sess.DirectDelete() {
		deleteMode.SetSelected(deleteModes[1])
	}

	accent := sess.DomainColor()
	swatches := container.NewHBox()
	var fillSwatches func()
	fillSwatches = func() {
		objs := []fyne.CanvasObject{}
		for _, v := range domainColorChoices(sess.DomainColor()) {
			objs = append(objs, newSwatch(v, v == accent, func() {
				accent = v
				fillSwatches()
			}))
		}
		swatches.Objects = objs
		swatches.Refresh()
	}
	fillSwatches()

	links := widget.NewCheck("Rendre les liens cliquables", nil)
	links.SetChecked(sess.ClickableLinks())

	items := []*widget.FormItem{
		widget.NewFormItem("Synchroniser toutes les", interval),
		widget.NewFormItem("Supprimer un message", deleteMode),
		widget.NewFormItem("Badges de mon domaine", swatches),
		widget.NewFormItem("Liens des messages", links),
	}
	items[0].HintText = "Les actions (lu, déplacer, supprimer…) partent aussitôt."
	items[1].HintText = "Dans la corbeille, la suppression est toujours définitive."
	items[2].HintText = "Adresses en @" + sess.Domain() + " dans le lecteur ; cercle vide : aucune couleur."
	items[3].HintText = "Adresse affichée avant l'ouverture ; texte sélectionnable sur demande."
	remember := c.rememberCheck(sess.Remembered())
	if c.svc.RememberAvailable() {
		item := widget.NewFormItem("Connexion", remember)
		item.HintText = "Sans mot de passe à l'ouverture, grâce au trousseau du système."
		items = append(items, item)
	}

	d := dialog.NewForm("Propriétés du compte", "Enregistrer", "Annuler", items, func(ok bool) {
		if !ok {
			return
		}
		every := opts[interval.SelectedIndex()]
		direct := deleteMode.Selected == deleteModes[1]
		keep := remember.Checked
		clickable := links.Checked
		if every == sess.SyncInterval() && direct == sess.DirectDelete() && accent == sess.DomainColor() &&
			clickable == sess.ClickableLinks() && (remember.Hidden || keep == sess.Remembered()) {
			return
		}
		background(3*time.Minute, // le trousseau peut demander son mot de passe
			func(ctx context.Context) (struct{}, error) {
				if every != sess.SyncInterval() {
					if err := sess.SetSyncInterval(ctx, every); err != nil {
						return struct{}{}, err
					}
				}
				if direct != sess.DirectDelete() {
					if err := sess.SetDirectDelete(ctx, direct); err != nil {
						return struct{}{}, err
					}
				}
				if accent != sess.DomainColor() {
					if err := sess.SetDomainColor(ctx, accent); err != nil {
						return struct{}{}, err
					}
				}
				if clickable != sess.ClickableLinks() {
					if err := sess.SetClickableLinks(ctx, clickable); err != nil {
						return struct{}{}, err
					}
				}
				switch {
				case remember.Hidden || keep == sess.Remembered():
				case keep:
					return struct{}{}, sess.Remember(ctx)
				default:
					return struct{}{}, sess.Forget(ctx)
				}
				return struct{}{}, nil
			},
			func(_ struct{}, err error) {
				if err != nil {
					dialog.ShowInformation("Propriétés du compte", userMessage(err), c.win)
				}
				if c.sess == sess {
					h.preview.refreshAccent(sess)
					h.preview.refreshLinks(sess)
				}
			})
	}, c.win)
	d.Resize(fyne.NewSize(460, 0))
	d.Show()
}

// domainColorChoices : « aucune », les 9 couleurs de la palette, et la
// couleur actuelle si elle est personnalisée (#rrggbb).
func domainColorChoices(current string) []string {
	values := []string{""}
	for i := 1; i < len(folderPalette); i++ {
		values = append(values, strconv.Itoa(i))
	}
	if strings.HasPrefix(current, "#") {
		values = append(values, current)
	}
	return values
}
