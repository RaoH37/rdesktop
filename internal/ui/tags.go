package ui

import (
	"cmp"
	"context"
	"image/color"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// Section « Tags », sous l'arbre des dossiers : titre (clic droit : ajouter
// un tag), puis un tag par ligne avec sa couleur (clic droit : modifier,
// supprimer).

// tagIcon : étiquette (Fyne n'en a pas), de la couleur du tag. Tracé de
// l'icône « label » de Material Design (Google, licence Apache 2.0).
var tagIcon = theme.NewThemedResource(fyne.NewStaticResource("label.svg", []byte(
	`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">`+
		`<path fill="#000000" d="M17.63 5.84C17.27 5.33 16.67 5 16 5L5 5.01C3.9 5.01 3 5.9 3 7v10c0 1.1.9 1.99 2 1.99L16 19c.67 0 1.27-.33 1.63-.84L22 12l-4.37-6.16z"/></svg>`)))

// coloredTagIcon : icône d'un tag de couleur c (comme Folder.Color).
func coloredTagIcon(c string) fyne.Resource {
	if name := folderColorName(c); name != "" {
		return theme.NewColoredResource(tagIcon, name)
	}
	return tagIcon
}

// tagColors : couleur de chaque tag, par ID ("" : tag sans couleur).
func tagColors(tags []appsync.Tag) map[string]string {
	m := make(map[string]string, len(tags))
	for _, t := range tags {
		m[t.ID] = t.Color
	}
	return m
}

// messageTagColor : couleur du premier tag du message (dans l'ordre du
// serveur) ; les tags inconnus localement (supprimés) sont sautés. "" :
// aucune couleur.
func messageTagColor(tagIDs []string, colors map[string]string) string {
	for _, id := range tagIDs {
		if c, ok := colors[id]; ok {
			return c
		}
	}
	return ""
}

// tagBackground : fond d'une ligne de message taguée : la couleur du tag,
// atténuée pour que le texte reste lisible (thème clair ou sombre).
func tagBackground(c string) color.Color {
	col, ok := parseFolderColor(c)
	if !ok {
		return color.Transparent
	}
	col.A = tagBackgroundAlpha
	return col
}

// tagBackgroundAlpha : opacité du fond d'une ligne taguée.
const tagBackgroundAlpha = 0x66

// sortTags : tags par nom, sans tenir compte de la casse.
func sortTags(tags []appsync.Tag) {
	slices.SortStableFunc(tags, func(a, b appsync.Tag) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
}

// tagRow : ligne d'un tag. Clic : onTap ; clic droit : onMenu.
// Le clic gauche doit être géré ici : le pilote de Fyne envoie le clic à l'objet le plus haut
// qui gère un clic (gauche ou droit) ; la ligne de la liste, en dessous, ne le recevrait pas.
type tagRow struct {
	widget.BaseWidget
	index  int
	onTap  func(index int)
	onMenu func(index int, pos fyne.Position)
	icon   *widget.Icon
	name   *widget.Label
}

func newTagRow(onTap func(index int), onMenu func(index int, pos fyne.Position)) *tagRow {
	r := &tagRow{onTap: onTap, onMenu: onMenu, icon: widget.NewIcon(tagIcon), name: widget.NewLabel("")}
	r.name.Truncation = fyne.TextTruncateEllipsis
	r.ExtendBaseWidget(r)
	return r
}

func (r *tagRow) set(index int, t appsync.Tag) {
	r.index = index
	r.name.SetText(t.Name)
	r.icon.SetResource(coloredTagIcon(t.Color))
}

func (r *tagRow) Tapped(*fyne.PointEvent) {
	if r.onTap != nil {
		r.onTap(r.index)
	}
}

func (r *tagRow) TappedSecondary(ev *fyne.PointEvent) {
	if r.onMenu != nil {
		r.onMenu(r.index, ev.AbsolutePosition)
	}
}

func (r *tagRow) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.NewBorder(nil, nil, r.icon, nil, r.name))
}

// newTagSection : titre et liste des tags de h.
func (h *homeScreen) newTagSection() fyne.CanvasObject {
	h.tagList = widget.NewList(
		func() int { return len(h.tags) },
		func() fyne.CanvasObject { return newTagRow(h.selectTag, h.tagMenu) },
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*tagRow).set(i, h.tags[i]) },
	)
	// Clic sur un tag : la liste des messages affiche ceux qui le portent.
	h.tagList.OnSelected = func(i widget.ListItemID) {
		if i < len(h.tags) {
			h.openTag(h.tags[i].ID)
		}
	}
	header := newSectionHeader(tagIcon, "Tags", func(pos fyne.Position) {
		menu := fyne.NewMenu("", fyne.NewMenuItem("Ajouter un tag…", func() { h.askTag(nil) }))
		widget.ShowPopUpMenuAtPosition(menu, h.c.win.Canvas(), pos)
	})
	return container.NewBorder(header, nil, nil, nil, h.tagList)
}

// selectTag : clic sur la ligne d'un tag. Un tag déjà sélectionné est rouvert
// (List.Select ne rappelle pas OnSelected pour l'élément déjà sélectionné).
func (h *homeScreen) selectTag(index int) {
	if index >= len(h.tags) {
		return
	}
	if h.tagID == h.tags[index].ID {
		h.openTag(h.tagID)
		return
	}
	h.tagList.Select(index)
}

// tagMenu : clic droit sur un tag : le modifier (nom, couleur) ou le supprimer.
func (h *homeScreen) tagMenu(index int, pos fyne.Position) {
	if index >= len(h.tags) {
		return
	}
	t := h.tags[index]
	menu := fyne.NewMenu("",
		fyne.NewMenuItem("Modifier…", func() { h.askTag(&t) }),
		fyne.NewMenuItem("Supprimer", func() { h.confirmDeleteTag(t) }),
	)
	widget.ShowPopUpMenuAtPosition(menu, h.c.win.Canvas(), pos)
}

// confirmDeleteTag : suppression d'un tag après confirmation (les messages
// perdent ce tag sur le serveur).
func (h *homeScreen) confirmDeleteTag(t appsync.Tag) {
	sess := h.sess
	msg := "Supprimer le tag « " + t.Name + " » ?\nLes messages qui le portent le perdront."
	d := dialog.NewConfirm("Supprimer le tag", msg, func(ok bool) {
		if !ok {
			return
		}
		background(10*time.Second,
			func(ctx context.Context) (struct{}, error) { return struct{}{}, sess.DeleteTag(ctx, t.ID) },
			func(_ struct{}, err error) {
				if h.c.sess != sess {
					return
				}
				if err != nil {
					dialog.ShowInformation("Supprimer le tag", userMessage(err), h.c.win)
				}
				h.reloadTags()
			})
	}, h.c.win)
	d.SetConfirmText("Supprimer")
	d.SetDismissText("Annuler")
	d.Show()
}
