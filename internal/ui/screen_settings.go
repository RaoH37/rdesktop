package ui

import (
	"context"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/account"
)

// Paramètres > Interface : écran complet, menus à gauche (Thèmes, Police),
// formulaire du menu choisi à droite. Chaque choix s'applique tout de suite
// à toute l'application et est enregistré dans les préférences de app.db.

// Préférences d'interface (app.db, globales à tous les comptes).
const (
	prefUITheme    = "ui_theme"
	prefUIFont     = "ui_font"
	prefUITextSize = "ui_text_size"
)

// loadUISettings lit les réglages d'interface ; valeurs par défaut pour ce
// qui manque ou est illisible.
func loadUISettings(ctx context.Context, svc *account.Service) uiSettings {
	s := defaultUISettings()
	if v, err := svc.AppPref(ctx, prefUITheme); err == nil && v != "" {
		s.Theme = v
	}
	if v, err := svc.AppPref(ctx, prefUIFont); err == nil {
		s.Font = v
	}
	if v, err := svc.AppPref(ctx, prefUITextSize); err == nil && v != "" {
		s.TextSize, _ = strconv.Atoi(v)
	}
	return s.normalize()
}

func saveUISettings(ctx context.Context, svc *account.Service, s uiSettings) error {
	for k, v := range map[string]string{
		prefUITheme: s.Theme, prefUIFont: s.Font, prefUITextSize: strconv.Itoa(s.TextSize),
	} {
		if err := svc.SetAppPref(ctx, k, v); err != nil {
			return err
		}
	}
	return nil
}

// applyUISettings enregistre s et l'applique à toute l'application. Les
// polices sont chargées hors du thread UI (fc-match, lecture de fichiers).
// Les changements rapprochés sont appliqués dans l'ordre : seul le dernier
// demandé compte.
func (c *controller) applyUISettings(s uiSettings) {
	c.uiGen++
	gen, svc := c.uiGen, c.svc
	background(10*time.Second,
		func(ctx context.Context) (*appTheme, error) {
			th := newAppTheme(s)
			return th, saveUISettings(ctx, svc, th.settings)
		},
		func(th *appTheme, err error) {
			if err != nil {
				fyne.LogError("enregistrement des réglages d'interface", err)
			}
			if gen != c.uiGen || th == nil {
				return
			}
			c.th = th
			c.app.Settings().SetTheme(th)
		})
}

// showSettings affiche Paramètres > Interface. L'écran quitté reste dans la
// fenêtre, caché : il suit les changements de thème (Fyne repeint tout le
// contenu de la fenêtre) et revient tel quel avec « Retour » (la session et
// sa synchronisation continuent).
func (c *controller) showSettings() {
	if c.inSettings {
		return
	}
	prev, prevHome := c.win.Content(), c.home

	back := widget.NewButtonWithIcon("Retour", theme.NavigateBackIcon(), nil)
	back.Importance = widget.LowImportance
	title := widget.NewLabelWithStyle("Paramètres de l'interface", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	top := container.NewVBox(container.NewHBox(back, title), widget.NewSeparator())

	cur := c.th.settings
	forms := []settingsSection{
		{"Thèmes", theme.ColorPaletteIcon(), c.themeForm(&cur)},
		{"Police", theme.DocumentCreateIcon(), c.fontForm(&cur)},
	}
	right := container.NewStack()
	for _, f := range forms {
		right.Add(container.NewPadded(f.form))
	}
	show := func(i int) {
		for j, o := range right.Objects {
			if j == i {
				o.Show()
			} else {
				o.Hide()
			}
		}
		right.Refresh()
	}
	nav := widget.NewList(
		func() int { return len(forms) },
		func() fyne.CanvasObject {
			return container.NewBorder(nil, nil, widget.NewIcon(theme.ColorPaletteIcon()), nil, widget.NewLabel(""))
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			row := o.(*fyne.Container)
			row.Objects[0].(*widget.Label).SetText(forms[i].name)
			row.Objects[1].(*widget.Icon).SetResource(forms[i].icon)
		},
	)
	nav.OnSelected = show
	split := container.NewHSplit(nav, right)
	split.Offset = 0.22
	screen := container.NewBorder(top, nil, nil, nil, split)

	prev.Hide()
	c.showScreen(container.NewStack(prev, screen), nil)
	c.inSettings = true
	c.refreshMenu()
	nav.Select(0)

	back.OnTapped = func() {
		prev.Show()
		c.showScreen(prev, prevHome)
	}
}

type settingsSection struct {
	name string
	icon fyne.Resource
	form fyne.CanvasObject
}

// themeNames : libellés des thèmes, dans l'ordre affiché.
var themeNames = []struct{ id, label string }{
	{themeDark, "Sombre"},
	{themeLight, "Clair"},
	{themeContrast, "Fort contraste"},
}

// themeForm : choix du thème (s : réglages en cours d'édition).
func (c *controller) themeForm(s *uiSettings) fyne.CanvasObject {
	var labels []string
	selected := ""
	for _, t := range themeNames {
		labels = append(labels, t.label)
		if t.id == s.Theme {
			selected = t.label
		}
	}
	radio := widget.NewRadioGroup(labels, nil)
	radio.SetSelected(selected)
	radio.Required = true
	radio.OnChanged = func(label string) {
		for _, t := range themeNames {
			if t.label == label && t.id != s.Theme {
				s.Theme = t.id
				c.applyUISettings(*s)
			}
		}
	}
	return container.NewVBox(
		widget.NewLabelWithStyle("Thème", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		widget.NewLabel("Couleurs de toute l'application."),
		radio,
	)
}

// fontChoice : police proposée (value : valeur de uiSettings.Font).
type fontChoice struct{ value, label string }

// fontChoices : police du système, police intégrée, puis les familles
// installées qui contiennent filter (sans tenir compte de la casse).
func fontChoices(families []string, filter string) []fontChoice {
	out := []fontChoice{
		{fontSystem, "Police du système (par défaut)"},
		{fontBuiltin, "Police intégrée"},
	}
	filter = strings.ToLower(strings.TrimSpace(filter))
	if filter != "" {
		out = out[:0]
	}
	for _, f := range families {
		if filter == "" || strings.Contains(strings.ToLower(f), filter) {
			out = append(out, fontChoice{f, f})
		}
	}
	return out
}

// fontForm : choix de la police et de la taille du texte.
func (c *controller) fontForm(s *uiSettings) fyne.CanvasObject {
	var families []string
	choices := fontChoices(nil, "")

	list := widget.NewList(
		func() int { return len(choices) },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*widget.Label).SetText(choices[i].label) },
	)
	// selectCurrent sélectionne la police en cours dans la liste (sans la réappliquer).
	selecting := false
	selectCurrent := func() {
		selecting = true
		defer func() { selecting = false }()
		for i, ch := range choices {
			if ch.value == s.Font {
				list.Select(i)
				list.ScrollTo(i)
				return
			}
		}
		list.UnselectAll()
	}
	list.OnSelected = func(i widget.ListItemID) {
		if selecting || i >= len(choices) || choices[i].value == s.Font {
			return
		}
		s.Font = choices[i].value
		c.applyUISettings(*s)
	}

	search := widget.NewEntry()
	search.SetPlaceHolder("Rechercher une police")
	search.OnChanged = func(text string) {
		choices = fontChoices(families, text)
		list.Refresh()
		selectCurrent()
	}

	sizes := make([]string, 0, maxTextSize-minTextSize+1)
	for n := minTextSize; n <= maxTextSize; n++ {
		sizes = append(sizes, strconv.Itoa(n))
	}
	size := widget.NewSelect(sizes, nil)
	size.SetSelected(strconv.Itoa(s.TextSize))
	size.OnChanged = func(v string) {
		if n, err := strconv.Atoi(v); err == nil && n != s.TextSize {
			s.TextSize = n
			c.applyUISettings(*s)
		}
	}

	preview := widget.NewLabel("Aperçu : Portez ce vieux whisky au juge blond qui fume.")
	preview.Truncation = fyne.TextTruncateEllipsis

	// Liste des polices installées : hors du thread UI (fc-list).
	background(10*time.Second,
		func(context.Context) ([]string, error) { return systemFontFamilies(), nil },
		func(f []string, _ error) {
			families = f
			choices = fontChoices(families, search.Text)
			list.Refresh()
			selectCurrent()
		})
	selectCurrent()

	top := container.NewVBox(
		widget.NewLabelWithStyle("Taille du texte", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		container.NewHBox(size),
		preview,
		widget.NewSeparator(),
		widget.NewLabelWithStyle("Police", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		search,
	)
	return container.NewBorder(top, nil, nil, nil, list)
}
