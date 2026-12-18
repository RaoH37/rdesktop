package ui

import (
	"context"
	"errors"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/account"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// homeScreen : écran principal d'un compte ouvert. Il affiche uniquement la
// base locale (lisible hors ligne) ; la synchronisation tourne en tâche de
// fond et signale ses changements.
type homeScreen struct {
	c    *controller
	sess *account.Session

	status   *widget.Label
	tree     *widget.Tree
	list     *widget.List
	empty    *widget.Label
	preview  *messagePreview
	folders  folderTree
	headers  []appsync.Header
	folderID string // dossier affiché
	selected string // message sélectionné
	loadGen  int    // ignore les chargements dépassés
	asking   bool   // dialogue de nouveau mot de passe ouvert
}

func (c *controller) showHome() { c.buildHome() }

func (c *controller) buildHome() *homeScreen {
	h := &homeScreen{c: c, sess: c.sess, folders: newFolderTree(nil)}

	h.status = widget.NewLabel("")
	h.status.Truncation = fyne.TextTruncateEllipsis
	syncBtn := widget.NewButton("Synchroniser", func() {
		h.asking = false
		h.sess.SyncNow()
	})
	header := container.NewBorder(nil, nil,
		widget.NewLabelWithStyle(h.sess.Account.Email, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		container.NewHBox(syncBtn, widget.NewButton("Changer de compte", c.switchAccount)),
	)

	h.tree = widget.NewTree(
		func(id widget.TreeNodeID) []widget.TreeNodeID { return h.folders.children[id] },
		func(id widget.TreeNodeID) bool { return id == "" || len(h.folders.children[id]) > 0 },
		func(bool) fyne.CanvasObject {
			l := widget.NewLabel("")
			l.Truncation = fyne.TextTruncateEllipsis
			return l
		},
		func(id widget.TreeNodeID, _ bool, o fyne.CanvasObject) {
			o.(*widget.Label).SetText(h.folders.label(id))
		},
	)
	h.tree.OnSelected = h.openFolder

	h.list = widget.NewList(
		func() int { return len(h.headers) },
		func() fyne.CanvasObject { return newMessageRow() },
		func(i widget.ListItemID, o fyne.CanvasObject) { o.(*messageRow).set(h.headers[i], time.Now()) },
	)
	h.list.OnSelected = func(i widget.ListItemID) {
		if i < len(h.headers) {
			h.selected = h.headers[i].ID
			h.preview.show(h.headers[i])
		}
	}
	h.empty = widget.NewLabelWithStyle("Synchronisation en cours…", fyne.TextAlignCenter, fyne.TextStyle{Italic: true})
	h.preview = newMessagePreview()

	right := container.NewVSplit(container.NewStack(h.list, container.NewCenter(h.empty)), h.preview.root)
	right.Offset = 0.6
	split := container.NewHSplit(h.tree, right)
	split.Offset = 0.22

	c.setScreen(container.NewBorder(
		container.NewVBox(header, h.status, widget.NewSeparator()), nil, nil, nil, split))

	h.reload()
	sess := h.sess
	sess.StartSync(
		func(st appsync.Status) {
			fyne.Do(func() {
				if c.sess == sess {
					h.showStatus(st)
				}
			})
		},
		func() {
			fyne.Do(func() {
				if c.sess == sess {
					h.reload()
				}
			})
		})
	return h
}

func (h *homeScreen) showStatus(st appsync.Status) {
	msg := ""
	if st.Err != nil {
		msg = userMessage(st.Err)
	}
	h.status.SetText(syncStatusText(st, msg))
	if errors.Is(st.Err, account.ErrPasswordChanged) && !h.asking {
		h.asking = true
		h.c.askNewPassword(h.sess, func() {
			h.asking = false
			h.sess.SyncNow()
		})
	}
}

// reload relit les dossiers puis les messages du dossier affiché.
func (h *homeScreen) reload() {
	sess := h.sess
	background(30*time.Second, sess.Folders, func(folders []appsync.Folder, err error) {
		if h.c.sess != sess {
			return
		}
		if err != nil {
			dialog.ShowInformation("Erreur", userMessage(err), h.c.win)
			return
		}
		h.folders = newFolderTree(folders)
		h.tree.Refresh()
		if _, ok := h.folders.byID[h.folderID]; ok {
			h.loadHeaders()
			return
		}
		// Premier affichage, ou dossier disparu : Réception par défaut.
		h.folderID = ""
		if _, ok := h.folders.byID["2"]; ok {
			h.tree.Select("2") // déclenche openFolder
		} else {
			h.showHeaders(nil)
		}
	})
}

func (h *homeScreen) openFolder(id widget.TreeNodeID) {
	if id == h.folderID {
		return
	}
	h.folderID, h.selected = id, ""
	h.list.UnselectAll()
	h.preview.clear()
	h.loadHeaders()
}

func (h *homeScreen) loadHeaders() {
	h.loadGen++
	gen, sess, folderID := h.loadGen, h.sess, h.folderID
	background(30*time.Second,
		func(ctx context.Context) ([]appsync.Header, error) { return sess.Headers(ctx, folderID) },
		func(hs []appsync.Header, err error) {
			if h.c.sess != sess || gen != h.loadGen {
				return
			}
			if err != nil {
				dialog.ShowInformation("Erreur", userMessage(err), h.c.win)
				return
			}
			h.showHeaders(hs)
		})
}

func (h *homeScreen) showHeaders(hs []appsync.Header) {
	h.headers = hs
	switch {
	case len(hs) > 0:
		h.empty.Hide()
	case len(h.folders.byID) == 0:
		h.empty.SetText("Synchronisation en cours…")
		h.empty.Show()
	default:
		h.empty.SetText("Aucun message")
		h.empty.Show()
	}
	h.list.Refresh()
	// Garde la sélection si le message est toujours là.
	for i, x := range hs {
		if x.ID == h.selected {
			h.list.Select(i)
			return
		}
	}
	h.selected = ""
	h.list.UnselectAll()
	h.preview.clear()
}

// messageRow : une ligne de la liste des messages (correspondant et date,
// puis objet). Gras et pastille pour les non lus.
type messageRow struct {
	widget.BaseWidget
	from, subject, date *widget.Label
}

func newMessageRow() *messageRow {
	// Date du modèle au plus large format : List dimensionne les lignes
	// d'après le modèle.
	r := &messageRow{from: widget.NewLabel(""), subject: widget.NewLabel(""), date: widget.NewLabel("00/00/0000")}
	r.from.Truncation = fyne.TextTruncateEllipsis
	r.subject.Truncation = fyne.TextTruncateEllipsis
	r.ExtendBaseWidget(r)
	return r
}

func (r *messageRow) CreateRenderer() fyne.WidgetRenderer {
	top := container.NewBorder(nil, nil, nil, r.date, r.from)
	return widget.NewSimpleRenderer(container.NewVBox(top, r.subject))
}

func (r *messageRow) set(h appsync.Header, now time.Time) {
	from := listCorrespondent(h)
	if h.Unread() {
		from = "● " + from
	}
	r.from.TextStyle.Bold = h.Unread()
	r.from.SetText(from)
	r.subject.SetText(listSubject(h))
	r.date.SetText(listDate(h.Date, now))
	r.Refresh()
}

// messagePreview : en-tête et extrait du message sélectionné. L'affichage du
// contenu complet viendra avec la lecture des .eml.
type messagePreview struct {
	root                         fyne.CanvasObject
	subject, from, to, date, cc  *widget.Label
	ccRow                        *fyne.Container
	availability, fragment, hint *widget.Label
	meta, body                   *fyne.Container
}

func newMessagePreview() *messagePreview {
	p := &messagePreview{
		subject: widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		from:    widget.NewLabel(""), to: widget.NewLabel(""), cc: widget.NewLabel(""), date: widget.NewLabel(""),
		availability: widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Italic: true}),
		fragment:     widget.NewLabel(""),
		hint:         widget.NewLabelWithStyle("Sélectionnez un message.", fyne.TextAlignCenter, fyne.TextStyle{Italic: true}),
	}
	for _, l := range []*widget.Label{p.subject, p.from, p.to, p.cc} {
		l.Truncation = fyne.TextTruncateEllipsis
	}
	p.fragment.Wrapping = fyne.TextWrapWord
	p.ccRow = container.NewBorder(nil, nil, widget.NewLabel("Cc :"), nil, p.cc)
	p.meta = container.NewVBox(
		p.subject,
		container.NewBorder(nil, nil, widget.NewLabel("De :"), p.date, p.from),
		container.NewBorder(nil, nil, widget.NewLabel("À :"), nil, p.to),
		p.ccRow,
		p.availability,
		widget.NewSeparator(),
	)
	// Le fragment est au centre d'un Border : son retour à la ligne dispose
	// de toute la largeur et ne chevauche rien.
	p.body = container.NewBorder(p.meta, nil, nil, nil, container.NewVScroll(p.fragment))
	p.root = container.NewStack(p.body, container.NewCenter(p.hint))
	p.clear()
	return p
}

func (p *messagePreview) clear() {
	p.meta.Hide()
	p.fragment.SetText("")
	p.hint.Show()
	p.body.Refresh()
}

func (p *messagePreview) show(h appsync.Header) {
	p.subject.SetText(listSubject(h))
	p.from.SetText(fullAddress(h.From))
	p.to.SetText(addressList(h.To))
	p.cc.SetText(addressList(h.Cc))
	if len(h.Cc) > 0 {
		p.ccRow.Show()
	} else {
		p.ccRow.Hide()
	}
	p.date.SetText(fullDate(h.Date))
	if h.HasBody {
		p.availability.SetText("Contenu disponible hors ligne.")
	} else {
		p.availability.SetText("Contenu non disponible hors ligne.")
	}
	p.fragment.SetText(h.Fragment)
	p.hint.Hide()
	p.meta.Show()
	// Show/Hide ne recalculent pas la mise en page du Border parent.
	p.meta.Refresh()
	p.body.Refresh()
}

// askNewPassword : le serveur refuse le mot de passe qui a ouvert le compte
// local. On demande le nouveau, qui re-protège le compte local.
func (c *controller) askNewPassword(sess *account.Session, done func()) {
	entry := widget.NewPasswordEntry()
	msg := widget.NewLabel("Le serveur refuse votre mot de passe actuel.\n" +
		"S'il a été changé, saisissez le nouveau. Vous pouvez aussi continuer hors ligne.")
	dialog.ShowCustomConfirm("Nouveau mot de passe", "Valider", "Continuer hors ligne",
		container.NewVBox(msg, entry), func(ok bool) {
			if !ok {
				return
			}
			pw := entry.Text
			background(30*time.Second,
				func(ctx context.Context) (struct{}, error) { return struct{}{}, sess.UpdatePassword(ctx, pw) },
				func(_ struct{}, err error) {
					if err != nil {
						dialog.ShowInformation("Mot de passe", userMessage(err), c.win)
						return
					}
					done()
				})
		}, c.win)
}

// errorScreen affiche une erreur bloquante.
func errorScreen(msg string) fyne.CanvasObject {
	l := widget.NewLabel(msg)
	l.Wrapping = fyne.TextWrapWord
	return card(460, l)
}
