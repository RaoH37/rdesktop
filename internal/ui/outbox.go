package ui

import (
	"context"
	"fmt"
	"time"

	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/account"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// Boîte d'envoi vue de l'écran principal : bouton « Nouveau message », et
// sous lui l'état de la boîte d'envoi (messages en attente, refusés). Un
// message refusé par le serveur rouvre sa fenêtre de rédaction pour être
// corrigé ou abandonné.

// newComposeButton : bouton « Nouveau message », au-dessus des dossiers.
func (h *homeScreen) newComposeButton() *widget.Button {
	b := widget.NewButtonWithIcon("Nouveau message", theme.MailComposeIcon(), func() {
		h.c.openComposer(h.sess, account.Compose{}, "")
	})
	b.Importance = widget.HighImportance
	return b
}

// newOutboxButton : état de la boîte d'envoi, masqué quand elle est vide ;
// un clic rouvre les messages refusés.
func (h *homeScreen) newOutboxButton() *widget.Button {
	b := widget.NewButtonWithIcon("", theme.MailSendIcon(), func() {
		clear(h.keptFailed)
		h.checkOutbox()
	})
	b.Importance = widget.LowImportance
	b.Alignment = widget.ButtonAlignLeading
	b.Hide()
	return b
}

// outboxText : état de la boîte d'envoi ("" : vide).
func outboxText(pending, failed int) string {
	var s string
	switch {
	case pending == 1:
		s = "1 message en attente d'envoi"
	case pending > 1:
		s = fmt.Sprintf("%d messages en attente d'envoi", pending)
	}
	if failed > 0 {
		if s != "" {
			s += ", "
		}
		if failed == 1 {
			s += "1 non envoyé"
		} else {
			s += fmt.Sprintf("%d non envoyés", failed)
		}
	}
	return s
}

// checkOutbox relit la boîte d'envoi : met à jour son état, et rouvre la
// fenêtre de rédaction des messages refusés (sauf ceux déjà ouverts ou
// gardés pour plus tard par l'utilisateur).
func (h *homeScreen) checkOutbox() {
	sess := h.sess
	background(10*time.Second, func(ctx context.Context) ([]appsync.Outgoing, error) {
		return sess.Outbox(ctx)
	}, func(out []appsync.Outgoing, err error) {
		if h.c.sess != sess || err != nil {
			return
		}
		pending, failed := 0, 0
		for _, o := range out {
			if !o.Failed {
				pending++
				continue
			}
			failed++
			if h.keptFailed[o.Num] || h.c.composerFor(o.Num) != nil {
				continue
			}
			h.c.openComposer(sess, account.ComposeFromOutgoing(o),
				"Ce message n'a pas pu être envoyé : "+failureText(o.Cause)+".\nCorrigez-le puis envoyez-le de nouveau.")
		}
		text := outboxText(pending, failed)
		h.outbox.SetText(text)
		if text == "" {
			h.outbox.Hide()
		} else {
			h.outbox.Show()
		}
	})
}

// composerFor : fenêtre de rédaction ouverte pour le message refusé num.
func (c *controller) composerFor(num int64) *composer {
	for _, k := range c.composers {
		if k.base.Replace == num {
			return k
		}
	}
	return nil
}
