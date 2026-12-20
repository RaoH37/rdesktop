package ui

import (
	"context"
	"fmt"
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
	title := "Déplacer le message"
	if n := a.h.sel.len(); n > 1 {
		title = fmt.Sprintf("Déplacer %d messages", n)
	}
	dialog.ShowCustomConfirm(title, "Déplacer", "Annuler", sel, func(ok bool) {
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
