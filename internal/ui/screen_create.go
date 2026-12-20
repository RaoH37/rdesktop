package ui

import (
	"context"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/account"
)

// showCreate affiche le formulaire d'ajout de compte. cancel : action du
// bouton « Annuler » (nil : pas de bouton, c'est le premier compte).
func (c *controller) showCreate(cancel func()) {
	email := widget.NewEntry()
	email.SetPlaceHolder("prenom.nom@exemple.fr")
	password := widget.NewPasswordEntry()
	// Nom du serveur seulement : l'adresse complète (https, /service/soap)
	// est construite par account.SOAPURLForServer.
	server := widget.NewEntry()
	server.SetPlaceHolder("mail.exemple.fr")

	// Le serveur suit le domaine de l'email tant que l'utilisateur ne l'a
	// pas modifié.
	serverEdited, settingServer := false, false
	server.OnChanged = func(string) {
		if !settingServer {
			serverEdited = true
		}
	}
	email.OnChanged = func(s string) {
		if !serverEdited {
			settingServer = true
			server.SetText(account.DefaultServer(s))
			settingServer = false
		}
	}

	mailDir := widget.NewEntry()
	mailDir.SetPlaceHolder("Par défaut : dans le dossier de l'application")
	browse := widget.NewButton("Choisir…", func() {
		dialog.ShowFolderOpen(func(dir fyne.ListableURI, err error) {
			if err == nil && dir != nil {
				mailDir.SetText(dir.Path())
			}
		}, c.win)
	})

	form := widget.NewForm(
		widget.NewFormItem("Email", email),
		widget.NewFormItem("Mot de passe", password),
		widget.NewFormItem("Adresse du serveur", server),
		widget.NewFormItem("Dossier des mails", container.NewBorder(nil, nil, nil, browse, mailDir)),
	)

	status := widget.NewLabelWithStyle("", fyne.TextAlignCenter, fyne.TextStyle{})
	activity := widget.NewActivity()
	remember := c.rememberCheck(false)

	var submit *widget.Button
	inputs := []fyne.Disableable{email, password, server, mailDir, browse, remember}
	setBusy := func(busy bool) {
		for _, w := range inputs {
			if busy {
				w.Disable()
			} else {
				w.Enable()
			}
		}
		if busy {
			submit.Disable()
			activity.Start()
			activity.Show()
		} else {
			submit.Enable()
			activity.Stop()
			activity.Hide()
		}
	}

	// Le nombre de jours de contenu téléchargé garde sa valeur par défaut
	// (account.DefaultBodyDays) ; il se règlera dans les propriétés du compte.
	submit = widget.NewButton("Tester la connexion", func() {
		in := account.NewAccount{
			Email: email.Text, Password: password.Text, Server: server.Text,
			MailRoot: strings.TrimSpace(mailDir.Text),
		}
		setBusy(true)
		status.SetText("Vérification auprès du serveur…")
		background(30*time.Second,
			func(ctx context.Context) (*account.Session, error) { return c.svc.Create(ctx, in) },
			func(sess *account.Session, err error) {
				if err != nil {
					setBusy(false)
					c.showError(status, err)
					return
				}
				c.closeSession() // compte ouvert avant l'ajout
				c.startSession(sess, remember.Checked)
			})
	})
	submit.Importance = widget.HighImportance
	password.OnSubmitted = func(string) { submit.OnTapped() }
	activity.Hide()

	buttons := container.NewHBox(activity, submit)
	if cancel != nil {
		buttons.Objects = append([]fyne.CanvasObject{widget.NewButton("Annuler", cancel)}, buttons.Objects...)
	}

	title := widget.NewLabelWithStyle("Ajouter un nouveau compte de messagerie", fyne.TextAlignCenter, fyne.TextStyle{Bold: true})
	title.SizeName = theme.SizeNameSubHeadingText

	c.setScreen(card(560,
		title,
		form,
		container.NewCenter(remember),
		status,
		container.NewCenter(buttons),
	))
	c.win.Canvas().Focus(email)
}
