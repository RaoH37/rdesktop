package ui

import (
	"context"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/account"
	"github.com/RaoH37/rdesktop/internal/store"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// messageActions : barre d'actions sur le message sélectionné. Chaque action
// modifie la base locale (réponse immédiate) puis part vers le serveur avec
// la synchronisation ; l'écran est relu ensuite.
type messageActions struct {
	h   *homeScreen
	bar fyne.CanvasObject

	read, flag, move, del *widget.Button
}

func newMessageActions(h *homeScreen) *messageActions {
	a := &messageActions{h: h}
	a.read = widget.NewButtonWithIcon("", theme.MailComposeIcon(), a.toggleRead)
	a.flag = widget.NewButtonWithIcon("", theme.ConfirmIcon(), a.toggleFlag)
	a.move = widget.NewButtonWithIcon("Déplacer…", theme.FolderIcon(), a.askMove)
	a.del = widget.NewButtonWithIcon("Supprimer", theme.DeleteIcon(), a.delete)
	a.bar = container.NewHBox(a.read, a.flag, a.move, a.del)
	a.update(nil)
	return a
}

// update adapte les boutons au message sélectionné (nil : aucun).
func (a *messageActions) update(m *appsync.Header) {
	buttons := []*widget.Button{a.read, a.flag, a.move, a.del}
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

// askMove propose les autres dossiers du compte.
func (a *messageActions) askMove() {
	m := a.h.current()
	if m == nil {
		return
	}
	choices := moveTargets(a.h.folders, m.FolderID)
	labels := make([]string, len(choices))
	for i, c := range choices {
		labels[i] = c.Label
	}
	sel := widget.NewSelect(labels, nil)
	sel.PlaceHolder = "Choisir un dossier"
	dialog.ShowCustomConfirm("Déplacer le message", "Déplacer", "Annuler", sel, func(ok bool) {
		i := sel.SelectedIndex()
		if !ok || i < 0 {
			return
		}
		target := choices[i].ID
		a.run(func(ctx context.Context, s *account.Session, ids []string) error {
			return s.Move(ctx, ids, target)
		})
	}, a.h.c.win)
}

// delete met le message à la corbeille ; depuis la corbeille, le supprime
// définitivement après confirmation.
func (a *messageActions) delete() {
	m := a.h.current()
	if m == nil {
		return
	}
	if m.FolderID != store.TrashFolderID {
		a.run(func(ctx context.Context, s *account.Session, ids []string) error { return s.Trash(ctx, ids) })
		return
	}
	dialog.ShowConfirm("Supprimer définitivement",
		"Ce message sera supprimé définitivement, sur le serveur aussi.\nContinuer ?",
		func(ok bool) {
			if ok {
				a.run(func(ctx context.Context, s *account.Session, ids []string) error {
					return s.DeletePermanently(ctx, ids)
				})
			}
		}, a.h.c.win)
}

// run applique une action au message sélectionné, en tâche de fond (écriture
// en base), puis relit l'écran.
func (a *messageActions) run(action func(context.Context, *account.Session, []string) error) {
	if m := a.h.current(); m != nil {
		a.h.runOn(*m, action)
	}
}

// runOn applique une action au message m (sélectionné ou non : glisser-déposer),
// en tâche de fond (écriture en base), puis relit l'écran.
func (h *homeScreen) runOn(m appsync.Header, action func(context.Context, *account.Session, []string) error) {
	sess, ids := h.sess, []string{m.ID}
	if m.ID == h.selected {
		h.keepIndex = h.list.Length() // repère pour resélectionner si le message quitte la liste
		if i := h.indexOf(m.ID); i >= 0 {
			h.keepIndex = i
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
