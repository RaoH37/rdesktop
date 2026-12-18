package ui

import (
	"context"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/account"
)

// showCreate affiche le formulaire d'ajout de compte. cancelable : un bouton
// « Annuler » ramène à la sélection (absent quand c'est le premier compte).
func (c *controller) showCreate(cancelable bool) {
	email := widget.NewEntry()
	email.SetPlaceHolder("prenom.nom@exemple.fr")
	password := widget.NewPasswordEntry()
	soapURL := widget.NewEntry()
	soapURL.SetPlaceHolder("https://serveur/service/soap")

	// L'URL suit l'email tant que l'utilisateur ne l'a pas modifiée.
	urlEdited, settingURL := false, false
	soapURL.OnChanged = func(string) {
		if !settingURL {
			urlEdited = true
		}
	}
	email.OnChanged = func(s string) {
		if !urlEdited {
			settingURL = true
			soapURL.SetText(account.DefaultSOAPURL(s))
			settingURL = false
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

	bodyDays := widget.NewEntry()
	bodyDays.SetText(strconv.Itoa(account.DefaultBodyDays))

	form := widget.NewForm(
		widget.NewFormItem("Email", email),
		widget.NewFormItem("Mot de passe", password),
		widget.NewFormItem("URL SOAP", soapURL),
		widget.NewFormItem("Dossier des mails", container.NewBorder(nil, nil, nil, browse, mailDir)),
		widget.NewFormItem("Contenu des", container.NewBorder(nil, nil, nil, widget.NewLabel("derniers jours"), bodyDays)),
	)

	status := widget.NewLabel("")
	activity := widget.NewActivity()

	var submit *widget.Button
	inputs := []fyne.Disableable{email, password, soapURL, mailDir, browse, bodyDays}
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

	submit = widget.NewButton("Ajouter le compte", func() {
		days, err := strconv.Atoi(strings.TrimSpace(bodyDays.Text))
		if err != nil || days <= 0 {
			status.SetText("Le nombre de jours doit être un entier positif.")
			return
		}
		in := account.NewAccount{
			Email: email.Text, Password: password.Text, SOAPURL: soapURL.Text,
			MailRoot: strings.TrimSpace(mailDir.Text), BodyDays: days,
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
				c.sess = sess
				c.showHome()
			})
	})
	submit.Importance = widget.HighImportance
	password.OnSubmitted = func(string) { submit.OnTapped() }
	activity.Hide()

	buttons := container.NewHBox(activity, submit)
	if cancelable {
		buttons.Objects = append([]fyne.CanvasObject{widget.NewButton("Annuler", c.showStart)}, buttons.Objects...)
	}

	// Retours à la ligne explicites : un label en TextWrapWord dans une VBox
	// ne réserve qu'une ligne de hauteur (limite de Fyne) et chevauche la suite.
	intro := widget.NewLabel("Les identifiants sont vérifiés auprès du serveur.\n" +
		"Le mot de passe n'est jamais enregistré : il chiffre les données locales\n" +
		"du compte et vous sera demandé à chaque ouverture.")

	c.setScreen(card(560,
		widget.NewLabelWithStyle("Ajouter un compte Carbonio", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		intro,
		form,
		container.NewBorder(nil, nil, nil, buttons, status),
	))
	c.win.Canvas().Focus(email)
}
