package ui

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/account"
	"github.com/RaoH37/rdesktop/internal/store"
)

// showPicker affiche les comptes en tuiles, puis une tuile « Ajouter un
// compte ». Un clic sur un compte ouvre son écran de connexion (showLogin).
func (c *controller) showPicker(accounts []store.Account) {
	tiles := make([]fyne.CanvasObject, 0, len(accounts)+1)
	for _, acc := range accounts { // du plus récemment utilisé au plus ancien
		tiles = append(tiles, newTile(theme.AccountIcon(), acc.Email, serverHost(acc.SOAPURL),
			func() { c.openAccount(acc) }))
	}
	tiles = append(tiles, newTile(theme.ContentAddIcon(), "Ajouter un compte", "",
		func() { c.showCreate(c.showStart) }))

	title := widget.NewLabelWithStyle("Choisir un compte", fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	title.SizeName = theme.SizeNameSubHeadingText
	grid := container.NewGridWithColumns(min(len(tiles), tileColumns), tiles...)
	c.setScreen(container.NewCenter(container.NewVBox(title, grid)))
}

// tileColumns : tuiles par ligne au plus.
const tileColumns = 3

// serverHost : nom du serveur d'une URL SOAP, affiché sous l'adresse.
func serverHost(soapURL string) string {
	if u, err := url.Parse(soapURL); err == nil && u.Host != "" {
		return u.Host
	}
	return soapURL
}

// openAccount : un compte mémorisé sur cet ordinateur s'ouvre par le
// trousseau du système, sans mot de passe ; sinon (ou en cas d'échec),
// l'écran de connexion le demande.
func (c *controller) openAccount(acc store.Account) {
	if acc.DeviceKey == nil || !c.svc.RememberAvailable() {
		c.showLogin(acc, "")
		return
	}
	msg := widget.NewLabelWithStyle("Ouverture de "+acc.Email+"…", fyne.TextAlignCenter, fyne.TextStyle{})
	activity := widget.NewActivity()
	activity.Start()
	c.setScreen(card(460, container.NewCenter(activity), msg))
	// Le système peut demander de déverrouiller le trousseau : délai large.
	background(3*time.Minute,
		func(ctx context.Context) (*account.Session, error) { return c.svc.UnlockRemembered(ctx, acc.ID) },
		func(sess *account.Session, err error) {
			activity.Stop()
			if err != nil {
				c.showLogin(acc, "Ouverture automatique impossible : saisissez votre mot de passe.")
				return
			}
			c.sess = sess
			c.showHome()
		})
}

// showLogin : connexion à un compte (mot de passe), ou suppression du compte.
// notice : message affiché sous le mot de passe ("" : aucun).
func (c *controller) showLogin(acc store.Account, notice string) {
	password := widget.NewPasswordEntry()
	password.SetPlaceHolder("Mot de passe")
	// Message d'état : affiché seulement quand il a un texte (pas de ligne
	// vide entre le champ et le bouton).
	status := widget.NewLabelWithStyle(notice, fyne.TextAlignCenter, fyne.TextStyle{})
	status.Wrapping = fyne.TextWrapWord
	status.Hidden = notice == ""
	remember := c.rememberCheck(acc.DeviceKey != nil)
	var screen fyne.CanvasObject
	syncStatus := func() {
		status.Hidden = status.Text == ""
		if screen != nil {
			screen.Refresh()
		}
	}
	activity := widget.NewActivity()
	activity.Hide()

	// Proposé quand le mot de passe local est refusé : il a peut-être changé
	// sur le serveur.
	changed := widget.NewButton("J'ai changé mon mot de passe sur le serveur…", nil)
	changed.Importance = widget.LowImportance
	changed.Hide()

	var open, back, remove *widget.Button
	setBusy := func(busy bool) {
		for _, w := range []fyne.Disableable{password, remember, open, changed, back, remove} {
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
	}
	finish := func(sess *account.Session, err error) {
		setBusy(false)
		if err != nil {
			c.showError(status, err)
			if errors.Is(err, account.ErrWrongPassword) {
				changed.Show()
			}
			syncStatus()
			return
		}
		c.startSession(sess, remember.Checked)
	}

	open = widget.NewButton("Se connecter", func() {
		pw := password.Text
		setBusy(true)
		status.SetText("Déverrouillage…")
		syncStatus()
		// Hors ligne : aucune requête réseau ici, voir showHome pour la connexion.
		background(10*time.Second,
			func(ctx context.Context) (*account.Session, error) { return c.svc.Unlock(ctx, acc.ID, pw) },
			finish)
	})
	open.Importance = widget.HighImportance
	password.OnSubmitted = func(string) { open.OnTapped() }

	changed.OnTapped = func() {
		newPw := password.Text
		old := widget.NewPasswordEntry()
		msg := widget.NewLabel("Le mot de passe saisi va être vérifié auprès du serveur.\n" +
			"Saisissez l'ANCIEN mot de passe pour conserver les données locales.")
		dialog.ShowCustomConfirm("Mot de passe changé", "Valider", "Annuler",
			container.NewVBox(msg, old), func(ok bool) {
				if !ok {
					return
				}
				setBusy(true)
				status.SetText("Vérification auprès du serveur…")
				syncStatus()
				background(30*time.Second,
					func(ctx context.Context) (*account.Session, error) {
						return c.svc.Rekey(ctx, acc.ID, old.Text, newPw)
					}, finish)
			}, c.win)
	}

	back = widget.NewButtonWithIcon("Retour", theme.NavigateBackIcon(), c.showStart)
	back.Importance = widget.LowImportance
	remove = widget.NewButton("Supprimer le compte…", func() {
		c.confirmDelete(acc.Email, 0, func() { c.deleteAccount(acc.ID) })
	})
	remove.Importance = widget.DangerImportance

	email := widget.NewLabelWithStyle(acc.Email, fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	email.SizeName = theme.SizeNameSubHeadingText
	email.Truncation = fyne.TextTruncateEllipsis
	host := widget.NewLabelWithStyle(serverHost(acc.SOAPURL), fyne.TextAlignCenter, fyne.TextStyle{})
	host.Importance = widget.LowImportance

	screen = evenCard(460,
		container.NewCenter(widget.NewIcon(theme.AccountIcon())),
		email,
		host,
		password,
		remember,
		status,
		container.NewCenter(container.NewHBox(activity, open)),
		changed,
		widget.NewSeparator(),
		container.NewBorder(nil, nil, back, remove),
	)
	c.setScreen(screen)
	c.win.Canvas().Focus(password)
}

// confirmDelete demande confirmation avant de supprimer un compte de cet
// ordinateur. pending : actions pas encore envoyées, qui seront perdues.
func (c *controller) confirmDelete(email string, pending int, onOK func()) {
	msg := "Supprimer " + email + " de cet ordinateur ?\n\n" +
		"Les mails téléchargés seront effacés. Le compte sur le serveur n'est pas modifié."
	if pending > 0 {
		msg += fmt.Sprintf("\n\n%d modification(s) pas encore envoyée(s) au serveur seront perdues.", pending)
	}
	d := dialog.NewConfirm("Supprimer le compte", msg, func(ok bool) {
		if ok {
			onOK()
		}
	}, c.win)
	d.SetConfirmText("Supprimer")
	d.SetConfirmImportance(widget.DangerImportance)
	d.Show()
}

// deleteAccount ferme le compte s'il est ouvert, le supprime (en tâche de
// fond : effacer les mails peut être long), puis revient au démarrage.
func (c *controller) deleteAccount(id string) {
	if c.sess != nil && c.sess.Account.ID == id {
		c.closeSession()
	}
	c.setScreen(card(460, widget.NewLabelWithStyle("Suppression du compte…", fyne.TextAlignCenter, fyne.TextStyle{Italic: true})))
	background(2*time.Minute,
		func(ctx context.Context) (struct{}, error) { return struct{}{}, c.svc.Delete(ctx, id) },
		func(_ struct{}, err error) {
			c.showStart()
			if err != nil {
				dialog.ShowInformation("Suppression du compte", userMessage(err), c.win)
			}
		})
}
