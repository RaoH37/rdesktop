package ui

import (
	"context"
	"errors"
	"fmt"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/account"
	"github.com/RaoH37/rdesktop/internal/store"
)

// showPicker affiche la sélection d'un compte existant et la saisie du mot de passe.
func (c *controller) showPicker(accounts []store.Account) {
	emails := make([]string, len(accounts))
	byEmail := make(map[string]store.Account, len(accounts))
	for i, a := range accounts {
		emails[i] = a.Email
		byEmail[a.Email] = a
	}

	choice := widget.NewRadioGroup(emails, nil)
	choice.Required = true
	choice.SetSelected(emails[0]) // le plus récemment utilisé

	password := widget.NewPasswordEntry()
	password.SetPlaceHolder("Mot de passe")
	status := widget.NewLabelWithStyle("", fyne.TextAlignCenter, fyne.TextStyle{})
	activity := widget.NewActivity()
	activity.Hide()

	// Proposé quand le mot de passe local est refusé : il a peut-être changé
	// sur le serveur.
	changed := widget.NewButton("J'ai changé mon mot de passe sur le serveur…", nil)
	changed.Importance = widget.LowImportance
	changed.Hide()

	var open *widget.Button
	setBusy := func(busy bool) {
		for _, w := range []fyne.Disableable{choice, password, open, changed} {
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
			return
		}
		c.sess = sess
		c.showHome()
	}

	open = widget.NewButton("Se connecter", func() {
		acc, pw := byEmail[choice.Selected], password.Text
		setBusy(true)
		status.SetText("Déverrouillage…")
		// Hors ligne : aucune requête réseau ici, voir showHome pour la connexion.
		background(10*time.Second,
			func(ctx context.Context) (*account.Session, error) { return c.svc.Unlock(ctx, acc.ID, pw) },
			finish)
	})
	open.Importance = widget.HighImportance
	password.OnSubmitted = func(string) { open.OnTapped() }

	changed.OnTapped = func() {
		acc, newPw := byEmail[choice.Selected], password.Text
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
				background(30*time.Second,
					func(ctx context.Context) (*account.Session, error) {
						return c.svc.Rekey(ctx, acc.ID, old.Text, newPw)
					}, finish)
			}, c.win)
	}

	remove := widget.NewButton("Supprimer…", func() {
		acc := byEmail[choice.Selected]
		c.confirmDelete(acc.Email, 0, func() { c.deleteAccount(acc.ID) })
	})
	remove.Importance = widget.DangerImportance

	add := widget.NewButton("Ajouter un compte", func() { c.showCreate(c.showStart) })

	c.setScreen(card(460,
		widget.NewLabelWithStyle("Choisir un compte", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		choice,
		password,
		status,
		container.NewCenter(container.NewHBox(activity, open)),
		changed,
		widget.NewSeparator(),
		container.NewHBox(add, remove),
	))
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
