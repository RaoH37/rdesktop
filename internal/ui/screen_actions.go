package ui

import (
	"context"
	"errors"
	"fmt"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/account"
	"github.com/RaoH37/rdesktop/internal/message"
	"github.com/RaoH37/rdesktop/internal/store"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// messageActions : barre d'actions sur le message sélectionné. Chaque action
// modifie la base locale (réponse immédiate) puis part vers le serveur avec
// la synchronisation ; l'écran est relu ensuite.
type messageActions struct {
	h   *homeScreen
	bar fyne.CanvasObject

	reply, replyAll, forward, read, flag, del *widget.Button
}

func newMessageActions(h *homeScreen) *messageActions {
	a := &messageActions{h: h}
	a.reply = widget.NewButtonWithIcon("Répondre", theme.MailReplyIcon(), func() { a.compose(replyOne) })
	a.replyAll = widget.NewButtonWithIcon("Répondre à tous", theme.MailReplyAllIcon(), func() { a.compose(replyAll) })
	a.forward = widget.NewButtonWithIcon("Faire suivre", theme.MailForwardIcon(), func() { a.compose(forward) })
	a.read = widget.NewButtonWithIcon("", theme.MailComposeIcon(), a.toggleRead)
	a.flag = widget.NewButtonWithIcon("", theme.ConfirmIcon(), a.toggleFlag)
	a.del = widget.NewButtonWithIcon("Supprimer", theme.DeleteIcon(), a.delete)
	// Les boutons passent à la ligne quand la colonne est étroite (la largeur
	// minimale de la fenêtre ne dépend pas de la barre).
	flow := &flowLayout{}
	a.bar = container.New(flow, a.reply, a.replyAll, a.forward, a.read, a.flag, a.del)
	flow.onHeight = func() {
		fyne.Do(func() {
			if h.reader != nil {
				h.reader.Refresh()
			}
		})
	}
	a.update(nil)
	return a
}

// update adapte les boutons au message sélectionné (nil : aucun).
func (a *messageActions) update(m *appsync.Header) {
	buttons := []*widget.Button{a.reply, a.replyAll, a.forward, a.read, a.flag, a.del}
	if m == nil {
		a.read.SetText("Marquer non lu")
		a.flag.SetText("Suivre")
		for _, b := range buttons {
			b.Disable()
		}
		return
	}
	for _, b := range buttons {
		b.Enable()
	}
	if a.h.sel.len() > 1 { // réponse et transfert : un seul message
		for _, b := range []*widget.Button{a.reply, a.replyAll, a.forward} {
			b.Disable()
		}
	}
	if m.Unread() {
		a.read.SetText("Marquer lu")
	} else {
		a.read.SetText("Marquer non lu")
	}
	if m.Flagged() {
		a.flag.SetText("Ne plus suivre")
	} else {
		a.flag.SetText("Suivre")
	}
}

func (a *messageActions) toggleRead() {
	if m := a.h.current(); m != nil {
		unread := m.Unread()
		a.run(func(ctx context.Context, s *account.Session, ids []string) error {
			return s.MarkRead(ctx, ids, unread)
		})
	}
}

func (a *messageActions) toggleFlag() {
	if m := a.h.current(); m != nil {
		flagged := m.Flagged()
		a.run(func(ctx context.Context, s *account.Session, ids []string) error {
			return s.SetFlagged(ctx, ids, !flagged)
		})
	}
}

// delete supprime les messages sélectionnés : à la corbeille, ou
// définitivement (après confirmation) s'ils y sont déjà ou si le compte est
// réglé ainsi (Propriétés du compte).
func (a *messageActions) delete() {
	ms := a.h.selectedHeaders()
	if len(ms) == 0 {
		return
	}
	toTrash, permanent := splitDelete(ms, a.h.sess.DirectDelete())
	trashIDs, permIDs := headerIDs(toTrash), headerIDs(permanent)
	action := func(ctx context.Context, s *account.Session, _ []string) error {
		if len(trashIDs) > 0 {
			if err := s.Trash(ctx, trashIDs); err != nil {
				return err
			}
		}
		if len(permIDs) > 0 {
			return s.DeletePermanently(ctx, permIDs)
		}
		return nil
	}
	if len(permIDs) == 0 {
		a.h.runOn(ms, action)
		return
	}
	dialog.ShowConfirm("Supprimer définitivement", deleteQuestion(len(permIDs), len(trashIDs)),
		func(ok bool) {
			if ok {
				a.h.runOn(ms, action)
			}
		}, a.h.c.win)
}

// splitDelete sépare les messages à mettre à la corbeille de ceux à
// supprimer définitivement : ceux qui sont déjà dans la corbeille, ou tous
// si direct.
func splitDelete(ms []appsync.Header, direct bool) (toTrash, permanent []appsync.Header) {
	for _, m := range ms {
		if direct || m.FolderID == store.TrashFolderID {
			permanent = append(permanent, m)
		} else {
			toTrash = append(toTrash, m)
		}
	}
	return toTrash, permanent
}

// deleteQuestion : confirmation d'une suppression définitive de permanent
// messages (et de la mise à la corbeille de toTrash autres).
func deleteQuestion(permanent, toTrash int) string {
	what := "Ce message sera supprimé"
	if permanent > 1 {
		what = fmt.Sprintf("Ces %d messages seront supprimés", permanent)
	}
	q := what + " définitivement, sur le serveur aussi."
	switch {
	case toTrash == 1:
		q += "\nLe message qui n'est pas dans la corbeille y sera mis."
	case toTrash > 1:
		q += fmt.Sprintf("\nLes %d messages qui ne sont pas dans la corbeille y seront mis.", toTrash)
	}
	return q + "\nContinuer ?"
}

func headerIDs(ms []appsync.Header) []string {
	ids := make([]string, len(ms))
	for i, m := range ms {
		ids[i] = m.ID
	}
	return ids
}

// run applique une action aux messages sélectionnés.
func (a *messageActions) run(action func(context.Context, *account.Session, []string) error) {
	a.h.runOn(a.h.selectedHeaders(), action)
}

// runOn applique une action aux messages ms (sélectionnés ou non :
// glisser-déposer), en tâche de fond (écriture en base), puis relit l'écran.
func (h *homeScreen) runOn(ms []appsync.Header, action func(context.Context, *account.Session, []string) error) {
	if len(ms) == 0 {
		return
	}
	sess := h.sess
	ids := make([]string, len(ms))
	for i, m := range ms {
		ids[i] = m.ID
		// Repère pour resélectionner si la sélection quitte la liste : la
		// position du premier message sélectionné concerné.
		if h.keepIndex < 0 && h.sel.has(m.ID) {
			h.keepIndex = h.indexOf(m.ID)
		}
	}
	background(10*time.Second,
		func(ctx context.Context) (struct{}, error) { return struct{}{}, action(ctx, sess, ids) },
		func(_ struct{}, err error) {
			if h.c.sess != sess {
				return
			}
			if err != nil {
				dialog.ShowInformation("Erreur", userMessage(err), h.c.win)
			}
			h.reload()
		})
}

// Sortes de rédaction depuis un message reçu.
type composeKind int

const (
	replyOne composeKind = iota
	replyAll
	forward
)

// compose ouvre la fenêtre de rédaction d'une réponse ou d'un transfert du
// message sélectionné (un seul). Le contenu est lu sur le disque, ou
// téléchargé ; hors ligne sans contenu, une réponse part des en-têtes (sans
// citation) et un transfert est impossible.
func (a *messageActions) compose(kind composeKind) {
	m := a.h.current()
	if m == nil || a.h.sel.len() != 1 {
		return
	}
	h, sess, hdr := a.h, a.h.sess, *m
	background(time.Minute, func(ctx context.Context) (*message.Message, error) {
		msg, err := sess.OpenMessage(ctx, hdr.ID)
		if err != nil && kind != forward && errors.Is(err, account.ErrBodyUnavailable) {
			return account.HeaderMessage(hdr), nil
		}
		return msg, err
	}, func(msg *message.Message, err error) {
		if h.c.sess != sess {
			return
		}
		if err != nil {
			dialog.ShowInformation("Erreur", userMessage(err), h.c.win)
			return
		}
		var c account.Compose
		switch kind {
		case forward:
			c = account.ForwardCompose(msg, hdr.ID)
		default:
			c = account.ReplyCompose(msg, hdr.ID, kind == replyAll, sess.Account.Email)
		}
		h.c.openComposer(sess, c, "")
	})
}

// messageMenu : clic droit sur un message de la liste. Un message hors de la
// sélection devient la sélection (comme un clic) ; le menu agit ensuite sur
// la sélection, comme la barre d'actions.
func (h *homeScreen) messageMenu(m appsync.Header, pos fyne.Position) {
	if !h.sel.has(m.ID) {
		h.clickMessage(m.ID, false, false)
	}
	if h.current() == nil {
		return
	}
	widget.ShowPopUpMenuAtPosition(h.actions.menu(), h.c.win.Canvas(), pos)
}

// menu : actions du menu contextuel de la liste, pour la sélection en cours
// (réponse, transfert et source : un seul message).
func (a *messageActions) menu() *fyne.Menu {
	m := a.h.current()
	single := m != nil && a.h.sel.len() == 1
	item := func(label string, icon fyne.Resource, enabled bool, action func()) *fyne.MenuItem {
		it := fyne.NewMenuItem(label, action)
		it.Icon = icon
		it.Disabled = !enabled
		return it
	}
	read := "Marquer comme non lu"
	if m != nil && m.Unread() {
		read = "Marquer comme lu"
	}
	flag := "Suivre"
	if m != nil && m.Flagged() {
		flag = "Ne plus suivre"
	}
	return fyne.NewMenu("",
		item("Répondre", theme.MailReplyIcon(), single, func() { a.compose(replyOne) }),
		item("Répondre à tous", theme.MailReplyAllIcon(), single, func() { a.compose(replyAll) }),
		item("Faire suivre", theme.MailForwardIcon(), single, func() { a.compose(forward) }),
		fyne.NewMenuItemSeparator(),
		item(read, theme.MailComposeIcon(), m != nil, a.toggleRead),
		item(flag, theme.ConfirmIcon(), m != nil, a.toggleFlag),
		item("Supprimer", theme.DeleteIcon(), m != nil, a.delete),
		fyne.NewMenuItemSeparator(),
		item("Afficher la source", theme.FileTextIcon(), single, a.h.showSource),
	)
}
