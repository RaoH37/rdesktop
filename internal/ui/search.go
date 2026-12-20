package ui

import (
	"context"
	"slices"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// Section « Recherche » de la colonne de gauche, sous les dossiers : bouton
// « + » dans le titre (ouvre le formulaire, screen_search.go), puis les
// recherches enregistrées dans le logiciel (jamais sur le serveur).

// searchRow : ligne de la section. Clic : onTap ; clic droit : onMenu (le clic
// gauche doit être géré ici, voir tagRow).
type searchRow struct {
	widget.BaseWidget
	index  int
	onTap  func(index int)
	onMenu func(index int, pos fyne.Position)
	icon   *widget.Icon
	name   *widget.Label
}

func newSearchRow(onTap func(int), onMenu func(int, fyne.Position)) *searchRow {
	r := &searchRow{onTap: onTap, onMenu: onMenu, icon: widget.NewIcon(theme.HistoryIcon()), name: widget.NewLabel("")}
	r.name.Truncation = fyne.TextTruncateEllipsis
	r.ExtendBaseWidget(r)
	return r
}

func (r *searchRow) set(index int, name string) {
	r.index = index
	r.name.SetText(name)
}

func (r *searchRow) Tapped(*fyne.PointEvent) {
	if r.onTap != nil {
		r.onTap(r.index)
	}
}

func (r *searchRow) TappedSecondary(ev *fyne.PointEvent) {
	if r.onMenu != nil {
		r.onMenu(r.index, ev.AbsolutePosition)
	}
}

func (r *searchRow) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.NewBorder(nil, nil, r.icon, nil, r.name))
}

// newSearchSection : titre et liste de la section « Recherche ».
func (h *homeScreen) newSearchSection() fyne.CanvasObject {
	h.searchList = widget.NewList(
		func() int { return len(h.searches) },
		func() fyne.CanvasObject { return newSearchRow(h.tapSearch, h.searchMenu) },
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*searchRow).set(i, h.searches[i].Name) },
	)
	h.searchList.OnSelected = func(i widget.ListItemID) {
		if i < len(h.searches) && h.searches[i].ID != h.searchID {
			h.openSearch(h.searches[i].Criteria, h.searches[i].ID)
		}
	}
	add := newTooltipButton("", "Rechercher des messages", h.ov, h.showSearchForm)
	add.Icon, add.Importance = theme.ContentAddIcon(), widget.LowImportance
	header := newSectionHeader(theme.SearchIcon(), "Recherche", func(pos fyne.Position) {
		menu := fyne.NewMenu("", fyne.NewMenuItem("Rechercher des messages…", h.showSearchForm))
		widget.ShowPopUpMenuAtPosition(menu, h.c.win.Canvas(), pos)
	}).withAction(add)
	return container.NewBorder(header, nil, nil, nil, h.searchList)
}

// tapSearch : clic sur une recherche enregistrée. Une recherche déjà affichée
// est relancée (List.Select ne rappelle pas OnSelected).
func (h *homeScreen) tapSearch(index int) {
	if index < len(h.searches) && h.searches[index].ID == h.searchID {
		h.loadHeaders()
		return
	}
	h.searchList.Select(index)
}

// reselectSearch : la recherche enregistrée affichée reste sélectionnée dans
// la liste (sa position a pu changer).
func (h *homeScreen) reselectSearch() {
	if i := slices.IndexFunc(h.searches, func(s appsync.SavedSearch) bool { return s.ID == h.searchID }); i >= 0 && h.searchID != "" {
		h.searchList.Select(i)
	} else {
		h.searchList.UnselectAll()
	}
}

// searchMenu : clic droit sur une recherche enregistrée.
func (h *homeScreen) searchMenu(index int, pos fyne.Position) {
	if index >= len(h.searches) {
		return
	}
	s := h.searches[index]
	menu := fyne.NewMenu("",
		fyne.NewMenuItem("Modifier…", func() { h.editSearch(s) }),
		fyne.NewMenuItem("Supprimer", func() { h.confirmDeleteSearch(s) }),
	)
	widget.ShowPopUpMenuAtPosition(menu, h.c.win.Canvas(), pos)
}

func (h *homeScreen) confirmDeleteSearch(s appsync.SavedSearch) {
	dialog.ShowConfirm("Supprimer la recherche",
		"Supprimer la recherche enregistrée « "+s.Name+" » ?\nLes messages ne sont pas touchés.",
		func(ok bool) {
			if !ok {
				return
			}
			sess := h.sess
			background(10*time.Second,
				func(ctx context.Context) (struct{}, error) { return struct{}{}, sess.DeleteSearch(ctx, s.ID) },
				func(_ struct{}, err error) {
					if h.c.sess != sess {
						return
					}
					if err != nil {
						dialog.ShowInformation("Supprimer la recherche", userMessage(err), h.c.win)
						return
					}
					if h.searchID == s.ID {
						h.searchID = "" // les résultats restent affichés, comme une recherche non enregistrée
					}
					if h.searchForm != nil && h.searchForm.loadedID == s.ID {
						h.searchForm.loadedID = ""
					}
					h.reloadSearches()
				})
		}, h.c.win)
}

// reloadSearches relit les recherches enregistrées depuis la base.
func (h *homeScreen) reloadSearches() {
	sess := h.sess
	background(10*time.Second, sess.SavedSearches, func(l []appsync.SavedSearch, err error) {
		if h.c.sess != sess || err != nil {
			return // erreur de lecture : déjà signalée par la lecture des dossiers
		}
		h.searches = l
		h.searchList.Refresh()
		if h.searchID != "" && !slices.ContainsFunc(l, func(s appsync.SavedSearch) bool { return s.ID == h.searchID }) {
			h.searchID = ""
		}
		h.reselectSearch()
	})
}

// openSearch affiche les messages qui remplissent c (id : recherche
// enregistrée, "" sinon) ; aucun dossier ni tag n'est alors sélectionné.
func (h *homeScreen) openSearch(c appsync.Criteria, id string) {
	h.tree.UnselectAll()
	if h.tagID != "" {
		h.tagID = ""
		h.tagList.UnselectAll()
	}
	h.folderID, h.keepIndex = "", -1
	h.search, h.searchID = &c, id
	h.reselectSearch()
	h.sel.only("")
	h.showReader()
	h.preview.clear()
	h.actions.update(nil)
	h.loadHeaders()
}

// searchAddress : loupe d'un badge d'adresse ; messages dont l'expéditeur ou
// un destinataire est cette adresse (le nom, à défaut d'adresse), hors
// corbeille et spam. La popin de recherche n'est pas modifiée.
func (h *homeScreen) searchAddress(a appsync.Address) {
	q := a.Email
	if q == "" {
		q = a.Name
	}
	if q == "" {
		return
	}
	h.openSearch(appsync.Criteria{Address: q}, "")
}

// leaveSearch : retour à un dossier ou à un tag.
func (h *homeScreen) leaveSearch() {
	if h.search == nil {
		return
	}
	h.search, h.searchID = nil, ""
	h.searchList.UnselectAll()
}
