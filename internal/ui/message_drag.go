package ui

import (
	"context"
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"

	"github.com/RaoH37/rdesktop/internal/account"
	"github.com/RaoH37/rdesktop/internal/store"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// Glisser-déposer d'un message de la liste vers un dossier de l'arbre.
//
// Fyne n'a pas de glisser-déposer entre widgets (voir dnd.go) : la ligne de
// message implémente fyne.Draggable ; pendant le glisser, un fantôme suit le
// pointeur dans la couche overlay de l'écran et le dossier survolé est
// surligné ; au relâchement, le message est déplacé (Session.Move, ou Trash
// vers la corbeille), comme avec le bouton « Déplacer… ».

// messageDrag : glisser en cours.
type messageDrag struct {
	msgs   []appsync.Header // messages glissés (tous du dossier affiché)
	ghost  fyne.CanvasObject
	grab   fyne.Position // décalage du fantôme par rapport au pointeur
	mouse  fyne.Position // dernière position absolue du pointeur
	target *folderRow    // dossier survolé qui accepte le message, sinon nil
}

// dragMessage : mouvement du glisser d'une ligne de message. Une ligne
// sélectionnée emporte toute la sélection ; sinon, son seul message (la
// sélection ne change pas). Les messages sont fixés au début du glisser : la
// ligne peut être réutilisée pour un autre message si la liste est relue
// pendant le glisser (synchronisation).
func (h *homeScreen) dragMessage(m appsync.Header, ev *fyne.DragEvent) {
	d := h.drag
	if d == nil {
		msgs := []appsync.Header{m}
		if h.sel.has(m.ID) {
			msgs = h.selectedHeaders()
		}
		d = &messageDrag{msgs: msgs, ghost: messageGhost(msgs)}
		d.grab = fyne.NewPos(2*theme.Padding(), 2*theme.Padding()) // en bas à droite : le dossier visé reste lisible
		h.drag = d
		h.ov.add(d.ghost)
	}
	d.mouse = ev.AbsolutePosition
	d.ghost.Move(h.ov.toLocal(d.mouse.Add(d.grab)))
	h.setDropTarget(h.dropTargetAt(d.mouse, d.msgs))
}

// endMessageDrag : relâchement ; déplace le message si un dossier l'accepte.
func (h *homeScreen) endMessageDrag() {
	d := h.drag
	if d == nil {
		return
	}
	h.drag = nil
	h.ov.remove(d.ghost)
	target := h.dropTargetAt(d.mouse, d.msgs)
	h.setDropTarget(nil)
	if target == nil {
		return
	}
	folderID := target.id
	h.runOn(d.msgs, func(ctx context.Context, s *account.Session, ids []string) error {
		if folderID == store.TrashFolderID {
			return s.Trash(ctx, ids)
		}
		return s.Move(ctx, ids, folderID)
	})
}

// dropTargetAt : ligne de dossier sous le pointeur (abs) qui accepte les
// messages ms, sinon nil. Seules les lignes affichées dans la zone visible de
// l'arbre comptent.
func (h *homeScreen) dropTargetAt(abs fyne.Position, ms []appsync.Header) *folderRow {
	if !h.tree.Visible() || !contains(h.tree, abs) {
		return nil
	}
	for _, r := range h.folderRows {
		if r.id != "" && r.Visible() && contains(r, abs) {
			if !canDropMessages(ms, r.id, h.folders) {
				return nil
			}
			return r
		}
	}
	return nil
}

// canDropMessages : les messages ms peuvent-ils être déposés dans le dossier
// id ? Pas dans un dossier inconnu, ni si tous y sont déjà.
func canDropMessages(ms []appsync.Header, id string, t folderTree) bool {
	if _, known := t.byID[id]; !known {
		return false
	}
	for _, m := range ms {
		if m.FolderID != id {
			return true
		}
	}
	return false
}

// setDropTarget surligne r (nil : aucun dossier).
func (h *homeScreen) setDropTarget(r *folderRow) {
	if h.dropRow == r {
		return
	}
	if h.dropRow != nil {
		h.dropRow.setDropTarget(false)
	}
	h.dropRow = r
	if r != nil {
		r.setDropTarget(true)
	}
}

// messageGhost : étiquette qui suit le pointeur (objet du message, ou nombre
// de messages). Objets canvas uniquement : la couche overlay laisse passer
// les événements.
func messageGhost(ms []appsync.Header) fyne.CanvasObject {
	label := fmt.Sprintf("%d messages", len(ms))
	if len(ms) == 1 {
		label = ghostText(listSubject(ms[0]))
	}
	text := canvas.NewText(label, theme.Color(theme.ColorNameForegroundOnPrimary))
	text.TextSize = theme.TextSize()
	pad := theme.InnerPadding()
	size := text.MinSize().AddWidthHeight(2*pad, pad)
	bg := canvas.NewRectangle(withAlpha(theme.Color(theme.ColorNamePrimary), 0xd0))
	bg.CornerRadius = theme.InputRadiusSize()
	bg.Resize(size)
	text.Move(fyne.NewPos(pad, pad/2))
	g := container.NewWithoutLayout(bg, text)
	g.Resize(size)
	return g
}

// ghostText : texte du fantôme, raccourci au besoin.
func ghostText(subject string) string {
	const maxRunes = 40
	r := []rune(subject)
	if len(r) > maxRunes {
		return string(r[:maxRunes-1]) + "…"
	}
	return subject
}
