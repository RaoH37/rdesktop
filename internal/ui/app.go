// Package ui contient l'interface Fyne de l'application.
//
// Règle : l'UI ne fait ni SQL ni réseau directement, elle passe par
// account.Service et account.Session. Les opérations potentiellement lentes
// tournent dans une goroutine (helper background), et le résultat revient
// sur le thread UI par fyne.Do.
package ui

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/account"
	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/keystore"
)

const appID = "io.github.raoh37.rdesktop"

// controller fait le lien entre les écrans et garde la session ouverte.
type controller struct {
	app  fyne.App
	win  fyne.Window
	th   *appTheme
	svc  *account.Service
	sess *account.Session // nil tant qu'aucun compte n'est ouvert
	home *homeScreen      // écran principal affiché, sinon nil

	inSettings bool // Paramètres > Interface affiché
	// launching : premier affichage ; le dernier compte utilisé s'ouvre seul
	// s'il est mémorisé sur cet ordinateur (showStart).
	launching bool
	uiGen     int // dernier réglage d'interface demandé (applyUISettings)
	// composers : fenêtres de rédaction ouvertes (fermées avec la session).
	composers []*composer
}

// Run affiche l'application et bloque jusqu'à la fermeture de la fenêtre.
func Run(svc *account.Service) {
	a := app.NewWithID(appID)
	addTranslations()
	th := newAppTheme(loadUISettings(context.Background(), svc))
	a.Settings().SetTheme(th)

	c := &controller{app: a, th: th, svc: svc, win: a.NewWindow("rdesktop"), launching: true}
	c.win.Resize(fyne.NewSize(900, 640))
	c.win.SetMaster() // fermer cette fenêtre quitte l'appli
	c.win.Canvas().SetOnTypedKey(c.typedKey)
	c.showStart()
	c.win.ShowAndRun()
	c.closeSession()
}

// showStart : formulaire de création s'il n'y a aucun compte, sinon sélection.
func (c *controller) showStart() {
	accounts, err := c.svc.List(context.Background())
	if err != nil {
		c.setScreen(errorScreen("Impossible de lire la liste des comptes : " + err.Error()))
		return
	}
	if len(accounts) == 0 {
		c.showCreate(nil)
		return
	}
	launching := c.launching
	c.launching = false
	if launching && accounts[0].DeviceKey != nil { // le plus récemment utilisé
		c.openAccount(accounts[0])
		return
	}
	c.showPicker(accounts)
}

// rememberCheck : case « Se souvenir de moi sur cet ordinateur », masquée
// sans trousseau.
func (c *controller) rememberCheck(checked bool) *widget.Check {
	ch := widget.NewCheck("Se souvenir de moi sur cet ordinateur", nil)
	ch.SetChecked(checked)
	ch.Hidden = !c.svc.RememberAvailable()
	return ch
}

// startSession affiche le compte ouvert par mot de passe, puis le mémorise
// sur cet ordinateur (ou l'oublie) selon la case cochée. Un échec du
// trousseau n'empêche pas d'utiliser le compte.
func (c *controller) startSession(sess *account.Session, remember bool) {
	c.sess = sess
	c.showHome()
	if !c.svc.RememberAvailable() || remember == sess.Remembered() {
		return
	}
	background(3*time.Minute, func(ctx context.Context) (struct{}, error) {
		if remember {
			return struct{}{}, sess.Remember(ctx)
		}
		return struct{}{}, sess.Forget(ctx)
	}, func(_ struct{}, err error) {
		if err != nil && c.sess == sess {
			dialog.ShowInformation("Se souvenir de moi", userMessage(err), c.win)
		}
	})
}

// updateMenu reconstruit le menu principal selon l'écran affiché et le
// nombre de comptes :
//   - Synchroniser, Propriétés du compte…, Diagnostic… : sur l'écran principal ;
//   - Ajouter un nouveau compte… : s'il existe déjà un compte (sinon le
//     formulaire d'ajout est affiché) ;
//   - Changer de compte : compte ouvert et au moins un autre compte ;
//   - Supprimer ce compte… : sur l'écran principal.
func (c *controller) updateMenu(accounts int) {
	file := fyne.NewMenu("Fichier")
	add := func(items ...*fyne.MenuItem) { file.Items = append(file.Items, items...) }
	if h := c.home; h != nil {
		add(fyne.NewMenuItem("Synchroniser", h.syncNow),
			fyne.NewMenuItem("Propriétés du compte…", h.showProperties),
			fyne.NewMenuItem("Diagnostic…", h.showDiagnostic),
			fyne.NewMenuItemSeparator())
	}
	if accounts > 0 && !c.inSettings { // depuis les paramètres, « Annuler » ne saurait où revenir
		add(fyne.NewMenuItem("Ajouter un nouveau compte…", c.addAccount))
	}
	if accounts > 1 && c.sess != nil {
		add(fyne.NewMenuItem("Changer de compte", c.switchAccount))
	}
	if h := c.home; h != nil {
		add(fyne.NewMenuItemSeparator(), fyne.NewMenuItem("Supprimer ce compte…", h.deleteAccount))
	}
	// Fyne ajoute « Quitter » au premier menu : « Fichier » n'est jamais vide.
	c.win.SetMainMenu(fyne.NewMainMenu(file,
		fyne.NewMenu("Paramètres", fyne.NewMenuItem("Interface…", c.showSettings)),
		fyne.NewMenu("Aide", fyne.NewMenuItem("Démo des composants", func() { showDemo(c.app, c.th) })),
	))
}

// refreshMenu met le menu à jour (à chaque changement d'écran).
func (c *controller) refreshMenu() {
	if accounts, err := c.svc.List(context.Background()); err == nil {
		c.updateMenu(len(accounts))
	}
}

// addAccount affiche le formulaire d'ajout. « Annuler » revient à l'écran
// quitté : l'écran principal tel quel (la session reste ouverte), sinon le
// démarrage.
func (c *controller) addAccount() {
	back := c.showStart
	if h := c.home; h != nil {
		back = func() { c.showScreen(h.root, h) }
	}
	c.showCreate(back)
}

func (c *controller) switchAccount() {
	c.closeSession()
	c.showStart()
}

func (c *controller) closeSession() {
	for _, k := range slices.Clone(c.composers) {
		k.closeNow()
	}
	c.composers = nil
	if c.sess != nil {
		c.sess.Close()
		c.sess = nil
	}
}

func (c *controller) setScreen(content fyne.CanvasObject) { c.showScreen(content, nil) }

// showScreen affiche content ; home : l'écran principal s'il s'agit de lui.
func (c *controller) showScreen(content fyne.CanvasObject, home *homeScreen) {
	c.home = home
	c.inSettings = false // showSettings le remet après coup
	c.win.SetContent(content)
	c.refreshMenu()
}

// typedKey : touches tapées quand aucun champ n'a le focus (un clic sur une
// ligne de la liste des messages, qui n'est pas focalisable, retire le focus).
// Suppr supprime les messages sélectionnés, comme le bouton « Supprimer » ;
// flèches haut et bas : message précédent ou suivant de la liste (Maj :
// étend la sélection). Rien tant qu'une fenêtre de dialogue ou une popin est
// ouverte, ni hors de l'écran principal.
func (c *controller) typedKey(ev *fyne.KeyEvent) {
	h := c.home
	if h == nil || c.win.Canvas().Overlays().Top() != nil {
		return
	}
	switch {
	case isDeleteKey(ev.Name, runtime.GOOS):
		h.actions.delete()
	case ev.Name == fyne.KeyUp, ev.Name == fyne.KeyDown:
		delta := 1
		if ev.Name == fyne.KeyUp {
			delta = -1
		}
		var mods fyne.KeyModifier
		if d, ok := fyne.CurrentApp().Driver().(desktop.Driver); ok {
			mods = d.CurrentKeyModifiers()
		}
		h.moveSelection(delta, mods&fyne.KeyModifierShift != 0)
	}
}

// isDeleteKey : touche de suppression d'un message. Les claviers Mac n'ont
// pas toujours de touche Suppr : leur touche « delete » est Retour arrière.
func isDeleteKey(k fyne.KeyName, goos string) bool {
	return k == fyne.KeyDelete || (goos == "darwin" && k == fyne.KeyBackspace)
}

// background exécute work hors du thread UI puis done sur le thread UI.
func background[T any](timeout time.Duration, work func(ctx context.Context) (T, error), done func(T, error)) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		v, err := work(ctx)
		fyne.Do(func() { done(v, err) })
	}()
}

// userMessage traduit une erreur en message lisible pour l'utilisateur.
func userMessage(err error) string {
	switch {
	case errors.Is(err, account.ErrNeedsServer):
		return "Connexion au serveur nécessaire : réessayez une fois en ligne."
	case errors.Is(err, carbonio.ErrAlreadyExists):
		return "Ce nom est déjà utilisé."
	case errors.Is(err, carbonio.ErrInvalidName):
		return "Nom refusé par le serveur."
	case errors.Is(err, account.ErrWrongPassword):
		return "Mot de passe incorrect."
	case errors.Is(err, carbonio.ErrBadCredentials):
		return "Email ou mot de passe refusé par le serveur."
	case errors.Is(err, carbonio.ErrUnreachable):
		return "Serveur injoignable : vérifiez l'adresse du serveur et votre connexion."
	case errors.Is(err, keystore.ErrUnavailable):
		return "Trousseau du système indisponible : le mot de passe restera demandé à chaque ouverture."
	case errors.Is(err, context.DeadlineExceeded):
		return "Le serveur ne répond pas (délai dépassé)."
	case errors.Is(err, carbonio.ErrNoToken),
		errors.Is(err, account.ErrAlreadyExists),
		errors.Is(err, account.ErrPasswordChanged),
		errors.Is(err, account.ErrNeedPassword),
		errors.Is(err, account.ErrBodyUnavailable),
		errors.Is(err, account.ErrInvalidInput):
		return capitalize(err.Error()) + "."
	}
	return "Erreur : " + err.Error()
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

// showError affiche une erreur dans le label de statut, ou dans une boîte de
// dialogue si le message est trop long pour tenir sur une ligne.
func (c *controller) showError(status *widget.Label, err error) {
	msg := userMessage(err)
	if utf8.RuneCountInString(msg) <= 60 {
		status.SetText(msg)
		return
	}
	status.SetText("Échec.")
	dialog.ShowInformation("Erreur", msg, c.win)
}

// card centre un contenu dans la fenêtre avec une largeur fixe.
func card(width float32, content ...fyne.CanvasObject) fyne.CanvasObject {
	box := container.New(&fixedWidth{width: width}, container.NewVBox(content...))
	return container.NewCenter(box)
}

// evenCard : comme card, avec le même écart visible entre les éléments
// (voir evenColumn).
func evenCard(width float32, content ...fyne.CanvasObject) fyne.CanvasObject {
	box := container.New(&fixedWidth{width: width}, container.New(&evenColumn{gap: evenGap}, content...))
	return container.NewCenter(box)
}

// evenGap : écart visible entre deux éléments d'un evenCard.
const evenGap = 14

// evenColumn : colonne dont les éléments visibles sont séparés par le même
// écart visible. Un widget.Label entoure son texte d'une marge intérieure :
// elle est déduite de l'écart, pour que l'espace entre deux textes soit le
// même qu'entre deux champs ou boutons (dont le bord est visible).
type evenColumn struct{ gap float32 }

func (e *evenColumn) MinSize(objs []fyne.CanvasObject) fyne.Size {
	var size fyne.Size
	var prev fyne.CanvasObject
	for _, o := range objs {
		if !o.Visible() {
			continue
		}
		m := o.MinSize()
		size.Width = max(size.Width, m.Width)
		if prev != nil {
			size.Height += e.space(prev, o)
		}
		size.Height += m.Height
		prev = o
	}
	return size
}

func (e *evenColumn) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	y := float32(0)
	var prev fyne.CanvasObject
	for _, o := range objs {
		if !o.Visible() {
			continue
		}
		if prev != nil {
			y += e.space(prev, o)
		}
		h := o.MinSize().Height
		o.Move(fyne.NewPos(0, y))
		o.Resize(fyne.NewSize(size.Width, h))
		y += h
		prev = o
	}
}

// space : écart à mettre entre a et b pour un écart visible de e.gap.
func (e *evenColumn) space(a, b fyne.CanvasObject) float32 {
	return e.gap - textPadding(a) - textPadding(b)
}

// textPadding : marge intérieure verticale autour d'un texte sans bord
// visible (widget.Label, bouton LowImportance), 0 sinon ; mesurée :
// (hauteur de l'élément - hauteur du texte) / 2.
func textPadding(o fyne.CanvasObject) float32 {
	var name fyne.ThemeSizeName
	var style fyne.TextStyle
	switch w := o.(type) {
	case *widget.Label:
		name, style = w.SizeName, w.TextStyle
	case *widget.Button:
		if w.Importance != widget.LowImportance || w.Icon != nil {
			return 0
		}
		style = fyne.TextStyle{Bold: true}
	default:
		return 0
	}
	if name == "" {
		name = theme.SizeNameText
	}
	th := fyne.CurrentApp().Settings().Theme()
	t := fyne.MeasureText("A", th.Size(name), style)
	return max(0, (o.MinSize().Height-t.Height)/2)
}

var _ fyne.Layout = (*evenColumn)(nil)

// fixedWidth : layout qui impose une largeur à son contenu.
type fixedWidth struct{ width float32 }

func (f *fixedWidth) MinSize(objs []fyne.CanvasObject) fyne.Size {
	h := float32(0)
	for _, o := range objs {
		h = max(h, o.MinSize().Height)
	}
	return fyne.NewSize(f.width, h)
}

func (f *fixedWidth) Layout(objs []fyne.CanvasObject, size fyne.Size) {
	for _, o := range objs {
		o.Resize(size)
		o.Move(fyne.NewPos(0, 0))
	}
}

var _ fyne.Layout = (*fixedWidth)(nil)
