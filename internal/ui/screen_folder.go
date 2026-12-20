package ui

import (
	"context"
	"fmt"
	"image/color"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/account"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// Vue d'un dossier, ouverte par un double-clic dans l'arbre : elle remplace
// la lecture d'un message (colonne de droite) jusqu'à la sélection d'un
// message ou un simple clic sur un dossier.

// folderColorNames : noms des couleurs de la palette (index 1 à 9).
var folderColorNames = [...]string{"", "bleu", "cyan", "vert", "violet", "rouge", "jaune", "rose", "gris", "orange"}

type folderInfo struct {
	h        *homeScreen
	folderID string

	root     fyne.CanvasObject
	icon     *widget.Icon
	title    *widget.Label
	count    *widget.Label
	unread   *widget.Label
	synced   *widget.Label
	children *widget.Label
	colorTxt *widget.Label
	swatches *fyne.Container

	// Paramétrage de tri du dossier (account.FolderSort).
	sortDate    *widget.RadioGroup
	unreadFirst *widget.Check
	toMeFirst   *widget.Check
	sortGen     int  // lecture en cours du tri : seule la dernière s'applique
	sortLoading bool // cases remplies par le code : ne rien enregistrer
}

// Choix de la date dans le paramétrage de tri.
const (
	sortNewestFirst = "Plus récents d'abord"
	sortOldestFirst = "Plus anciens d'abord"
)

func newFolderInfo(h *homeScreen) *folderInfo {
	v := &folderInfo{h: h, icon: widget.NewIcon(theme.FolderIcon()),
		title: widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		count: widget.NewLabel(""), unread: widget.NewLabel(""), synced: widget.NewLabel(""),
		children: widget.NewLabel(""), colorTxt: widget.NewLabel(""), swatches: container.NewHBox()}
	v.title.SizeName = theme.SizeNameSubHeadingText
	v.title.Truncation = fyne.TextTruncateEllipsis
	changed := func(bool) { v.saveSort() }
	v.sortDate = widget.NewRadioGroup([]string{sortNewestFirst, sortOldestFirst}, func(string) { v.saveSort() })
	v.sortDate.Required = true
	v.unreadFirst = widget.NewCheck("Non lus en premier", changed)
	v.toMeFirst = widget.NewCheck("Je suis dans « À » en premier", changed)

	form := widget.NewForm(
		widget.NewFormItem("Messages", v.count),
		widget.NewFormItem("Non lus", v.unread),
		widget.NewFormItem("Dernière synchronisation", v.synced),
		widget.NewFormItem("Sous-dossiers", v.children),
		widget.NewFormItem("Couleur", v.colorTxt),
	)
	v.root = container.NewVScroll(container.NewVBox(
		container.NewBorder(nil, nil, v.icon, nil, v.title),
		widget.NewSeparator(),
		form,
		container.NewPadded(v.swatches),
		widget.NewSeparator(),
		widget.NewLabelWithStyle("Paramétrage de tri", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		widget.NewForm(widget.NewFormItem("Date", v.sortDate)),
		v.unreadFirst,
		v.toMeFirst,
	))
	return v
}

// show affiche le dossier id avec les données de l'arbre ; faux s'il
// n'existe plus.
func (v *folderInfo) show(id string) bool {
	t := v.h.folders
	f, ok := t.byID[id]
	if !ok {
		return false
	}
	v.folderID = id
	v.icon.SetResource(folderIcon(false, f.Color))
	v.title.SetText(t.name(id))
	v.count.SetText(fmt.Sprint(f.Count))
	v.unread.SetText(fmt.Sprint(f.Unread))
	v.synced.SetText(syncedText(f.SyncedAt, time.Now()))
	v.children.SetText(fmt.Sprint(len(t.children[id])))
	v.colorTxt.SetText(colorText(f.Color))
	v.setSwatches(f)
	v.loadSort(id)
	return true
}

// sortControls : les cases du paramétrage de tri.
func (v *folderInfo) sortControls() []fyne.Disableable {
	return []fyne.Disableable{v.sortDate, v.unreadFirst, v.toMeFirst}
}

// loadSort lit le tri du dossier id et remplit les cases (désactivées pendant
// la lecture).
func (v *folderInfo) loadSort(id string) {
	v.sortGen++
	gen, sess := v.sortGen, v.h.sess
	if sess == nil { // pas de compte ouvert (tests de l'écran seul)
		return
	}
	for _, c := range v.sortControls() {
		c.Disable()
	}
	background(10*time.Second,
		func(ctx context.Context) (account.FolderSort, error) { return sess.FolderSort(ctx, id) },
		func(f account.FolderSort, err error) {
			if v.h.c.sess != sess || gen != v.sortGen || v.folderID != id {
				return
			}
			if err != nil {
				dialog.ShowInformation("Paramétrage de tri", userMessage(err), v.h.c.win)
				return
			}
			v.sortLoading = true
			v.sortDate.SetSelected(sortNewestFirst)
			if f.Ascending {
				v.sortDate.SetSelected(sortOldestFirst)
			}
			v.unreadFirst.SetChecked(f.UnreadFirst)
			v.toMeFirst.SetChecked(f.ToMeFirst)
			v.sortLoading = false
			for _, c := range v.sortControls() {
				c.Enable()
			}
		})
}

// saveSort enregistre le tri choisi, puis relit la liste si elle montre ce dossier.
func (v *folderInfo) saveSort() {
	if v.sortLoading || v.folderID == "" || v.h.sess == nil {
		return
	}
	f := account.FolderSort{
		Ascending:   v.sortDate.Selected == sortOldestFirst,
		UnreadFirst: v.unreadFirst.Checked,
		ToMeFirst:   v.toMeFirst.Checked,
	}
	sess, id := v.h.sess, v.folderID
	background(10*time.Second,
		func(ctx context.Context) (struct{}, error) { return struct{}{}, sess.SetFolderSort(ctx, id, f) },
		func(_ struct{}, err error) {
			if v.h.c.sess != sess {
				return
			}
			if err != nil {
				dialog.ShowInformation("Paramétrage de tri", userMessage(err), v.h.c.win)
				return
			}
			if v.h.folderID == id && v.h.tagID == "" {
				v.h.loadHeaders()
			}
		})
}

// syncedText : « aujourd'hui à 14:32 », « hier à 09:05 », « 12/11/2026 à 18:00 », « jamais ».
func syncedText(at, now time.Time) string {
	if at.IsZero() {
		return "jamais"
	}
	at = at.Local()
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	switch {
	case !at.Before(today):
		return "aujourd'hui à " + at.Format("15:04")
	case !at.Before(today.AddDate(0, 0, -1)):
		return "hier à " + at.Format("15:04")
	}
	return at.Format("02/01/2006 à 15:04")
}

// colorText : nom de la couleur d'un dossier.
func colorText(c string) string {
	if c == "" {
		return "aucune"
	}
	if c[0] == '#' {
		return "personnalisée (" + c + ")"
	}
	for i, name := range folderColorNames {
		if i > 0 && fmt.Sprint(i) == c {
			return name
		}
	}
	return "aucune"
}

// setSwatches : « aucune », les 9 couleurs de la palette, et la couleur
// personnalisée du dossier s'il en a une ; la couleur actuelle est entourée.
func (v *folderInfo) setSwatches(f appsync.Folder) {
	values := []string{""}
	for i := 1; i < len(folderPalette); i++ {
		values = append(values, fmt.Sprint(i))
	}
	if len(f.Color) > 0 && f.Color[0] == '#' {
		values = append(values, f.Color)
	}
	objs := make([]fyne.CanvasObject, len(values))
	for i, val := range values {
		objs[i] = newSwatch(val, val == f.Color, func() { v.setColor(val) })
	}
	v.swatches.Objects = objs
	v.swatches.Refresh()
}

func (v *folderInfo) setColor(c string) {
	sess, id := v.h.sess, v.folderID
	background(10*time.Second,
		func(ctx context.Context) (struct{}, error) { return struct{}{}, sess.SetFolderColor(ctx, id, c) },
		func(_ struct{}, err error) {
			if v.h.c.sess != sess {
				return
			}
			if err != nil {
				dialog.ShowInformation("Couleur du dossier", userMessage(err), v.h.c.win)
				return
			}
			v.h.reload() // arbre et vue relus depuis la base
		})
}

// swatch : pastille de couleur cliquable. value "" : sans couleur (cercle vide).
type swatch struct {
	widget.BaseWidget
	value    string
	selected bool
	onTap    func()
}

func newSwatch(value string, selected bool, onTap func()) *swatch {
	s := &swatch{value: value, selected: selected, onTap: onTap}
	s.ExtendBaseWidget(s)
	return s
}

func (s *swatch) Tapped(*fyne.PointEvent) {
	if !s.selected && s.onTap != nil {
		s.onTap()
	}
}

func (s *swatch) MinSize() fyne.Size {
	return fyne.NewSquareSize(theme.IconInlineSize() * 1.6)
}

func (s *swatch) CreateRenderer() fyne.WidgetRenderer {
	r := &swatchRenderer{s: s, dot: canvas.NewCircle(color.Transparent), ring: canvas.NewCircle(color.Transparent)}
	r.applyColors()
	return r
}

type swatchRenderer struct {
	s         *swatch
	dot, ring *canvas.Circle
}

// applyColors : couleurs du thème courant (relues à chaque Refresh).
func (r *swatchRenderer) applyColors() {
	if c, ok := parseFolderColor(r.s.value); ok {
		r.dot.FillColor = c
	} else {
		r.dot.StrokeColor = theme.Color(theme.ColorNameForeground)
		r.dot.StrokeWidth = 1.5
	}
	if r.s.selected {
		r.ring.StrokeColor = theme.Color(theme.ColorNameForeground)
		r.ring.StrokeWidth = 2
	}
}

func (r *swatchRenderer) Layout(size fyne.Size) {
	d := fyne.Min(size.Width, size.Height)
	pos := fyne.NewPos((size.Width-d)/2, (size.Height-d)/2)
	r.ring.Resize(fyne.NewSquareSize(d))
	r.ring.Move(pos)
	inset := d * 0.2
	r.dot.Resize(fyne.NewSquareSize(d - 2*inset))
	r.dot.Move(pos.AddXY(inset, inset))
}

func (r *swatchRenderer) MinSize() fyne.Size {
	return fyne.NewSquareSize(theme.IconInlineSize() * 1.6)
}
func (r *swatchRenderer) Refresh() {
	r.applyColors()
	canvas.Refresh(r.dot)
	canvas.Refresh(r.ring)
}
func (r *swatchRenderer) Objects() []fyne.CanvasObject { return []fyne.CanvasObject{r.ring, r.dot} }
func (r *swatchRenderer) Destroy()                     {}
