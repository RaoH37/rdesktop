package ui

import (
	"context"
	"fmt"
	"time"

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
	msgs  []appsync.Header // messages glissés (tous du dossier affiché)
	ghost fyne.CanvasObject
	grab  fyne.Position // décalage du fantôme par rapport au pointeur
	mouse fyne.Position // dernière position absolue du pointeur

	hover  string      // dossier sous le pointeur ("" : aucun), qu'il accepte ou non les messages
	expand *time.Timer // dépliage de hover après expandDelay, sinon nil
}

// expandDelay : survol d'un dossier replié pendant un glisser avant qu'il se
// déplie (pour atteindre ses sous-dossiers). Variable pour les tests.
var expandDelay = 2 * time.Second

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
	h.hoverFolder(d, h.folderAt(d.mouse))
	h.setDropTarget(h.dropTargetAt(d.mouse, d.msgs))
}

// hoverFolder : le pointeur passe sur le dossier id ("" : aucun). Un dossier
// replié qui a des sous-dossiers se déplie s'il reste survolé expandDelay
// (le glisser n'envoie rien tant que la souris ne bouge pas : minuteur).
func (h *homeScreen) hoverFolder(d *messageDrag, id string) {
	if id == d.hover {
		return
	}
	d.hover = id
	d.stopExpand()
	if id == "" || len(h.folders.children[id]) == 0 || h.tree.IsBranchOpen(id) {
		return
	}
	d.expand = time.AfterFunc(expandDelay, func() {
		fyne.Do(func() {
			if h.drag != d || d.hover != id {
				return // glisser fini, ou pointeur parti entre-temps
			}
			h.tree.OpenBranch(id)
			// Les lignes ont pu changer de dossier : cible relue sous le pointeur.
			h.setDropTarget(h.dropTargetAt(d.mouse, d.msgs))
		})
	})
}

func (d *messageDrag) stopExpand() {
	if d.expand != nil {
		d.expand.Stop()
		d.expand = nil
	}
}

// endMessageDrag : relâchement ; déplace le message si un dossier l'accepte.
func (h *homeScreen) endMessageDrag() {
	d := h.drag
	if d == nil {
		return
	}
	h.drag = nil
	d.stopExpand()
	h.ov.remove(d.ghost)
	folderID := h.dropTargetAt(d.mouse, d.msgs)
	h.setDropTarget("")
	if folderID == "" {
		return
	}
	h.runOn(d.msgs, func(ctx context.Context, s *account.Session, ids []string) error {
		if folderID == store.TrashFolderID {
			return s.Trash(ctx, ids)
		}
		return s.Move(ctx, ids, folderID)
	})
}

// folderAt : dossier dont la ligne est sous le pointeur (abs), "" sinon.
// Seules les lignes affichées dans la zone visible de l'arbre comptent
// (l'arbre garde aussi des lignes hors écran, en 0,0).
func (h *homeScreen) folderAt(abs fyne.Position) string {
	if !h.tree.Visible() || !contains(h.tree, abs) {
		return ""
	}
	for _, r := range h.folderRows {
		if r.id != "" && r.Visible() && contains(r, abs) {
			return r.id
		}
	}
	return ""
}

// dropTargetAt : dossier sous le pointeur (abs) qui accepte les messages ms,
// "" sinon.
func (h *homeScreen) dropTargetAt(abs fyne.Position, ms []appsync.Header) string {
	if id := h.folderAt(abs); id != "" && canDropMessages(ms, id, h.folders) {
		return id
	}
	return ""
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

// setDropTarget surligne le dossier id ("" : aucun). Le surlignage suit
// l'ID, pas l'objet ligne que l'arbre réutilise (voir le rappel de mise à
// jour de h.tree).
func (h *homeScreen) setDropTarget(id string) {
	if h.dropID == id {
		return
	}
	old := h.dropID
	h.dropID = id
	for _, x := range []string{old, id} {
		if x != "" {
			h.tree.RefreshItem(x)
		}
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
