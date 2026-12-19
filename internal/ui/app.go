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
	c.updateMenu(len(accounts))
	if len(accounts) == 0 {
		c.showCreate(false)
		return
	}
	c.showPicker(accounts)
}

// updateMenu reconstruit le menu principal. « Changer de compte » n'y figure
// que s'il y a plusieurs comptes.
func (c *controller) updateMenu(accounts int) {
	file := fyne.NewMenu("Fichier")
	if accounts > 1 {
		file.Items = append(file.Items, fyne.NewMenuItem("Changer de compte", c.switchAccount))
	}
	// Fyne ajoute « Quitter » au premier menu : « Fichier » n'est jamais vide.
	c.win.SetMainMenu(fyne.NewMainMenu(file,
		fyne.NewMenu("Aide", fyne.NewMenuItem("Démo des composants", func() { showDemo(c.app, c.th) })),
	))
}

// refreshMenu met le menu à jour après un ajout de compte.
func (c *controller) refreshMenu() {
	if accounts, err := c.svc.List(context.Background()); err == nil {
		c.updateMenu(len(accounts))
	}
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

func (c *controller) setScreen(content fyne.CanvasObject) {
	c.win.SetContent(content)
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
