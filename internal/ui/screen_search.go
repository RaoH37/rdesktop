package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// Popin « Rechercher des messages » : formulaire de recherche locale.
// Rechercher affiche les résultats dans la liste des messages et ferme la
// popin ; Enregistrer (un nom est nécessaire) l'ajoute aux recherches de la
// section ; Fermer la cache. Le formulaire est créé une fois et gardé : ni
// Fermer ni Rechercher ne le vident. Entrée dans un champ : Rechercher.

const (
	searchAllFolders = "Tous les dossiers"
	searchAllTags    = "Tous"
)

type searchForm struct {
	h   *homeScreen
	dlg *dialog.CustomDialog

	name, text, from, to, addr, subject *widget.Entry
	folder                              *widget.Select
	folderIDs                           []string // ID par option de folder ("" : tous)
	subfolders, trash                   *widget.Check
	tag                                 *widget.Select
	tagIDs                              []string // ID par option de tag ("" : tous)
	after, before                       *widget.DateEntry
	unread, flagged, attachment         *widget.Check
	save                                *widget.Button
	status                              *widget.Label

	// loadedID : recherche enregistrée chargée par « Modifier… » ; Enregistrer
	// sous le même nom la remplace sans confirmation.
	loadedID string
}

func newSearchForm(h *homeScreen) *searchForm {
	f := &searchForm{h: h,
		name: widget.NewEntry(), text: widget.NewEntry(), from: widget.NewEntry(),
		to: widget.NewEntry(), addr: widget.NewEntry(), subject: widget.NewEntry(),
		after: widget.NewDateEntry(), before: widget.NewDateEntry(),
		subfolders: widget.NewCheck("Avec les sous-dossiers", nil),
		trash:      widget.NewCheck("Avec la corbeille et le spam", nil),
		unread:     widget.NewCheck("Non lus", nil),
		flagged:    widget.NewCheck("Suivis", nil),
		attachment: widget.NewCheck("Avec pièce jointe", nil),
		status:     widget.NewLabel(""),
	}
	f.name.SetPlaceHolder("nécessaire pour enregistrer")
	f.text.SetPlaceHolder("dans l'objet, les adresses ou l'extrait")
	f.from.SetPlaceHolder("nom ou adresse")
	f.to.SetPlaceHolder("nom ou adresse (À ou Cc)")
	f.addr.SetPlaceHolder("nom ou adresse (De, À ou Cc)")
	f.folder = widget.NewSelect(nil, func(string) { f.updateFolderChecks() })
	f.tag = widget.NewSelect(nil, nil)
	f.status.Hide()

	// Entrée dans un champ de saisie : lance la recherche.
	for _, e := range []*widget.Entry{f.name, f.text, f.from, f.to, f.addr, f.subject, &f.after.Entry, &f.before.Entry} {
		e.OnSubmitted = func(string) { f.search() }
	}
	f.name.OnChanged = func(string) { f.updateSave() }

	form := widget.NewForm(
		widget.NewFormItem("Nom", f.name),
		widget.NewFormItem("Contient", f.text),
		widget.NewFormItem("De", f.from),
		widget.NewFormItem("À ou Cc", f.to),
		widget.NewFormItem("De, À ou Cc", f.addr),
		widget.NewFormItem("Objet", f.subject),
		widget.NewFormItem("Dossier", container.NewVBox(f.folder, f.subfolders, f.trash)),
		widget.NewFormItem("Tag", f.tag),
		widget.NewFormItem("Reçu à partir du", f.after),
		widget.NewFormItem("Reçu jusqu'au", f.before),
		widget.NewFormItem("Seulement", container.NewHBox(f.unread, f.flagged, f.attachment)),
	)
	run := widget.NewButtonWithIcon("Rechercher", theme.SearchIcon(), f.search)
	run.Importance = widget.HighImportance
	f.save = widget.NewButtonWithIcon("Enregistrer", theme.DocumentSaveIcon(), f.saveSearch)
	closeBtn := widget.NewButtonWithIcon("Fermer", theme.CancelIcon(), func() { f.dlg.Hide() })

	f.dlg = dialog.NewCustomWithoutButtons("Rechercher des messages", container.NewVBox(form, f.status), h.c.win)
	f.dlg.SetButtons([]fyne.CanvasObject{closeBtn, f.save, run})
	f.refreshChoices()
	f.updateSave()
	return f
}

// showSearchForm ouvre la popin, avec le formulaire laissé tel quel.
func (h *homeScreen) showSearchForm() {
	if h.searchForm == nil {
		h.searchForm = newSearchForm(h)
	}
	f := h.searchForm
	f.refreshChoices()
	f.setStatus("", widget.MediumImportance)
	f.dlg.Resize(fyne.NewSize(560, f.dlg.MinSize().Height))
	f.dlg.Show()
	h.c.win.Canvas().Focus(f.text)
}

// editSearch ouvre la popin avec la recherche enregistrée s.
func (h *homeScreen) editSearch(s appsync.SavedSearch) {
	if h.searchForm == nil {
		h.searchForm = newSearchForm(h)
	}
	h.searchForm.refreshChoices()
	h.searchForm.set(s.Name, s.ID, s.Criteria)
	h.showSearchForm()
}

// refreshChoices : dossiers et tags actuels, en gardant ceux qui sont choisis
// (disparus : « tous »).
func (f *searchForm) refreshChoices() {
	folderID, tagID := f.selectedFolder(), f.selectedTag()
	f.folderIDs = []string{""}
	options := []string{searchAllFolders}
	for _, c := range moveTargets(f.h.folders, "") {
		f.folderIDs = append(f.folderIDs, c.ID)
		options = append(options, c.Label)
	}
	f.folder.SetOptions(options)
	f.selectFolder(folderID)

	f.tagIDs = []string{""}
	options = []string{searchAllTags}
	for _, t := range f.h.tags {
		f.tagIDs = append(f.tagIDs, t.ID)
		options = append(options, t.Name)
	}
	f.tag.SetOptions(options)
	f.selectTag(tagID)
}

func (f *searchForm) selectedFolder() string { return pick(f.folderIDs, f.folder.SelectedIndex()) }
func (f *searchForm) selectedTag() string    { return pick(f.tagIDs, f.tag.SelectedIndex()) }

func (f *searchForm) selectFolder(id string) {
	f.folder.SetSelectedIndex(max(indexOf(f.folderIDs, id), 0))
	f.updateFolderChecks()
}

func (f *searchForm) selectTag(id string) { f.tag.SetSelectedIndex(max(indexOf(f.tagIDs, id), 0)) }

// pick : ids[i], "" hors limites (aucune option choisie).
func pick(ids []string, i int) string {
	if i < 0 || i >= len(ids) {
		return ""
	}
	return ids[i]
}

func indexOf(ids []string, id string) int {
	for i, x := range ids {
		if x == id {
			return i
		}
	}
	return -1
}

// updateFolderChecks : sous-dossiers pour un dossier choisi, corbeille et
// spam pour « Tous les dossiers ».
func (f *searchForm) updateFolderChecks() {
	if f.subfolders == nil {
		return // appel pendant la construction
	}
	if f.selectedFolder() == "" {
		f.subfolders.Disable()
		f.trash.Enable()
	} else {
		f.subfolders.Enable()
		f.trash.Disable()
	}
}

func (f *searchForm) updateSave() {
	if strings.TrimSpace(f.name.Text) == "" {
		f.save.Disable()
	} else {
		f.save.Enable()
	}
}

// set remplit le formulaire avec une recherche enregistrée.
func (f *searchForm) set(name, id string, c appsync.Criteria) {
	f.loadedID = id
	f.name.SetText(name)
	f.text.SetText(c.Text)
	f.from.SetText(c.From)
	f.to.SetText(c.To)
	f.addr.SetText(c.Address)
	f.subject.SetText(c.Subject)
	f.selectFolder(c.FolderID)
	f.subfolders.SetChecked(c.Subfolders)
	f.trash.SetChecked(c.IncludeTrash)
	f.selectTag(c.TagID)
	setDate(f.after, c.After)
	setDate(f.before, c.Before)
	f.unread.SetChecked(c.Unread)
	f.flagged.SetChecked(c.Flagged)
	f.attachment.SetChecked(c.Attachment)
}

func setDate(e *widget.DateEntry, d time.Time) {
	if d.IsZero() {
		e.SetText("")
		e.SetDate(nil)
		return
	}
	d = d.Local()
	e.SetDate(&d)
}

// criteria : critères saisis ; erreur si une date est illisible.
func (f *searchForm) criteria() (appsync.Criteria, error) {
	c := appsync.Criteria{
		Text: strings.TrimSpace(f.text.Text), From: strings.TrimSpace(f.from.Text),
		To: strings.TrimSpace(f.to.Text), Address: strings.TrimSpace(f.addr.Text),
		Subject:  strings.TrimSpace(f.subject.Text),
		FolderID: f.selectedFolder(), TagID: f.selectedTag(),
		Unread: f.unread.Checked, Flagged: f.flagged.Checked, Attachment: f.attachment.Checked,
	}
	if c.FolderID == "" {
		c.IncludeTrash = f.trash.Checked
	} else {
		c.Subfolders = f.subfolders.Checked
	}
	var err error
	if c.After, err = entryDay(f.after, "Reçu à partir du"); err != nil {
		return c, err
	}
	if c.Before, err = entryDay(f.before, "Reçu jusqu'au"); err != nil {
		return c, err
	}
	if !c.After.IsZero() && !c.Before.IsZero() && c.Before.Before(c.After) {
		return c, fmt.Errorf("« Reçu jusqu'au » est avant « Reçu à partir du »")
	}
	return c, nil
}

// entryDay : jour saisi, à minuit heure locale ; zéro si le champ est vide.
func entryDay(e *widget.DateEntry, label string) (time.Time, error) {
	if strings.TrimSpace(e.Text) == "" {
		return time.Time{}, nil
	}
	if e.Date == nil {
		return time.Time{}, fmt.Errorf("date « %s » illisible", label)
	}
	y, m, d := e.Date.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local), nil
}

func (f *searchForm) setStatus(text string, imp widget.Importance) {
	f.status.Importance = imp
	f.status.SetText(text)
	if text == "" {
		f.status.Hide()
	} else {
		f.status.Show()
	}
	f.dlg.Refresh()
}

// search : affiche les résultats dans la liste des messages et ferme la popin.
func (f *searchForm) search() {
	c, err := f.criteria()
	if err != nil {
		f.setStatus(capitalize(err.Error())+".", widget.DangerImportance)
		return
	}
	f.dlg.Hide()
	f.h.openSearch(c, "")
}

// saveSearch enregistre la recherche sous le nom saisi ; un nom pris par une
// autre recherche demande confirmation avant de la remplacer.
func (f *searchForm) saveSearch() {
	name := strings.TrimSpace(f.name.Text)
	if name == "" {
		f.setStatus("Donnez un nom à la recherche pour l'enregistrer.", widget.DangerImportance)
		return
	}
	c, err := f.criteria()
	if err != nil {
		f.setStatus(capitalize(err.Error())+".", widget.DangerImportance)
		return
	}
	for _, s := range f.h.searches {
		if !strings.EqualFold(s.Name, name) {
			continue
		}
		if s.ID == f.loadedID {
			f.store(s.ID, name, c)
			return
		}
		dialog.ShowConfirm("Enregistrer la recherche",
			"Une recherche « "+s.Name+" » existe déjà.\nLa remplacer ?",
			func(ok bool) {
				if ok {
					f.store(s.ID, name, c)
				}
			}, f.h.c.win)
		return
	}
	f.store("", name, c) // nouveau nom : nouvelle recherche (celle chargée reste)
}

func (f *searchForm) store(id, name string, c appsync.Criteria) {
	h, sess := f.h, f.h.sess
	background(10*time.Second,
		func(ctx context.Context) (string, error) { return sess.SaveSearch(ctx, id, name, c) },
		func(saved string, err error) {
			if h.c.sess != sess {
				return
			}
			if err != nil {
				f.setStatus(userMessage(err), widget.DangerImportance)
				return
			}
			f.loadedID = saved
			f.setStatus("Recherche « "+name+" » enregistrée.", widget.SuccessImportance)
			h.reloadSearches()
		})
}
