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
	"strings"
	"time"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/account"
	"github.com/RaoH37/rdesktop/internal/carbonio"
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
}

// Run affiche l'application et bloque jusqu'à la fermeture de la fenêtre.
func Run(svc *account.Service) {
	a := app.NewWithID(appID)
	th := newAppTheme()
	a.Settings().SetTheme(th)

	c := &controller{app: a, th: th, svc: svc, win: a.NewWindow("rdesktop")}
	c.win.Resize(fyne.NewSize(900, 640))
	c.win.SetMaster() // fermer cette fenêtre quitte l'appli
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
	c.showPicker(accounts)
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
	if accounts > 0 {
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
	if c.sess != nil {
		c.sess.Close()
		c.sess = nil
	}
}

func (c *controller) setScreen(content fyne.CanvasObject) { c.showScreen(content, nil) }

// showScreen affiche content ; home : l'écran principal s'il s'agit de lui.
func (c *controller) showScreen(content fyne.CanvasObject, home *homeScreen) {
	c.home = home
	c.win.SetContent(content)
	c.refreshMenu()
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
	case errors.Is(err, account.ErrWrongPassword):
		return "Mot de passe incorrect."
	case errors.Is(err, carbonio.ErrBadCredentials):
		return "Email ou mot de passe refusé par le serveur."
	case errors.Is(err, carbonio.ErrUnreachable):
		return "Serveur injoignable : vérifiez l'adresse du serveur et votre connexion."
	case errors.Is(err, context.DeadlineExceeded):
		return "Le serveur ne répond pas (délai dépassé)."
	case errors.Is(err, carbonio.ErrNoToken),
		errors.Is(err, account.ErrAlreadyExists),
		errors.Is(err, account.ErrPasswordChanged),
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
