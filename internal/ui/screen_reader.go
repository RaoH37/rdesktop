package ui

import (
	"context"
	"errors"
	"fmt"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/account"
	"github.com/RaoH37/rdesktop/internal/message"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// messageReader affiche le message sélectionné : en-têtes tout de suite
// (base locale), puis le corps et les pièces jointes une fois le .eml lu,
// depuis le disque ou téléchargé à la demande.
type messageReader struct {
	c    *controller
	root fyne.CanvasObject

	subject, from, to, cc, date *widget.Label
	ccRow                       *fyne.Container
	notice                      *widget.Label
	attachments                 *fyne.Container
	text                        *widget.Label
	scroll                      *container.Scroll
	hint                        *widget.Label
	meta, body                  *fyne.Container

	id string // message affiché ("" : aucun)
}

func newMessageReader(c *controller) *messageReader {
	r := &messageReader{
		c:       c,
		subject: widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		from:    widget.NewLabel(""), to: widget.NewLabel(""), cc: widget.NewLabel(""), date: widget.NewLabel(""),
		notice:      widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Italic: true}),
		attachments: container.NewVBox(),
		text:        widget.NewLabel(""),
		hint:        widget.NewLabelWithStyle("Sélectionnez un message.", fyne.TextAlignCenter, fyne.TextStyle{Italic: true}),
	}
	for _, l := range []*widget.Label{r.subject, r.from, r.to, r.cc, r.notice} {
		l.Truncation = fyne.TextTruncateEllipsis
	}
	r.text.Wrapping = fyne.TextWrapWord
	r.text.Selectable = true // copier une partie du texte
	r.ccRow = container.NewBorder(nil, nil, widget.NewLabel("Cc :"), nil, r.cc)
	r.meta = container.NewVBox(
		r.subject,
		container.NewBorder(nil, nil, widget.NewLabel("De :"), r.date, r.from),
		container.NewBorder(nil, nil, widget.NewLabel("À :"), nil, r.to),
		r.ccRow,
		r.notice,
		widget.NewSeparator(),
	)
	// Le texte est au centre d'un Border : son retour à la ligne dispose de
	// toute la largeur et ne chevauche rien. Les pièces jointes défilent
	// avec le texte, après lui.
	r.scroll = container.NewVScroll(container.NewVBox(r.text, r.attachments))
	r.body = container.NewBorder(r.meta, nil, nil, nil, r.scroll)
	r.root = container.NewStack(r.body, container.NewCenter(r.hint))
	r.clear()
	return r
}

func (r *messageReader) clear() { r.showHint("Sélectionnez un message.") }

// showMany : plusieurs messages sélectionnés (aucun n'est affiché).
func (r *messageReader) showMany(n int) {
	r.showHint(fmt.Sprintf("%d messages sélectionnés.", n))
}

func (r *messageReader) showHint(text string) {
	r.hint.SetText(text)
	r.id = ""
	r.meta.Hide()
	r.text.SetText("")
	r.attachments.RemoveAll()
	r.hint.Show()
	r.body.Refresh()
}

// open affiche l'en-tête de h, puis charge le corps en tâche de fond.
// Rien à faire si le message est déjà affiché (rechargement de la liste).
func (r *messageReader) open(sess *account.Session, h appsync.Header) {
	if h.ID == r.id {
		return
	}
	r.id = h.ID
	r.subject.SetText(listSubject(h))
	r.from.SetText(fullAddress(h.From))
	r.to.SetText(addressList(h.To))
	r.setCc(h.Cc)
	r.date.SetText(fullDate(h.Date))
	r.text.SetText(h.Fragment)
	r.attachments.RemoveAll()
	if h.HasBody {
		r.setNotice("Ouverture…")
	} else {
		r.setNotice("Téléchargement du contenu…")
	}
	r.hint.Hide()
	r.meta.Show()
	r.scroll.ScrollToTop()
	// Show/Hide ne recalculent pas la mise en page du Border parent.
	r.meta.Refresh()
	r.body.Refresh()

	id := h.ID
	background(2*time.Minute,
		func(ctx context.Context) (*message.Message, error) { return sess.OpenMessage(ctx, id) },
		func(msg *message.Message, err error) {
			if r.id != id || r.c.sess != sess {
				return // un autre message a été sélectionné entre-temps
			}
			if err != nil {
				if errors.Is(err, account.ErrBodyUnavailable) {
					r.setNotice("Contenu non disponible hors ligne : seul l'extrait est affiché.")
				} else {
					r.setNotice(userMessage(err))
				}
				r.meta.Refresh()
				r.body.Refresh()
				return
			}
			r.show(sess, id, msg)
		})
}

// setNotice affiche un avertissement, ou masque la ligne s'il est vide.
func (r *messageReader) setNotice(s string) {
	r.notice.SetText(s)
	if s == "" {
		r.notice.Hide()
	} else {
		r.notice.Show()
	}
}

func (r *messageReader) setCc(cc []appsync.Address) {
	r.cc.SetText(addressList(cc))
	if len(cc) > 0 {
		r.ccRow.Show()
	} else {
		r.ccRow.Hide()
	}
}

// show affiche le message analysé. Les en-têtes du .eml complètent ceux de la
// base (À et Cc complets, date d'envoi).
func (r *messageReader) show(sess *account.Session, id string, msg *message.Message) {
	if len(msg.To) > 0 {
		r.to.SetText(addressList(convertAddresses(msg.To)))
	}
	if len(msg.Cc) > 0 {
		r.setCc(convertAddresses(msg.Cc))
	}
	r.setNotice(readerNotice(msg))
	text := msg.Text
	if text == "" {
		text = "(message sans texte)"
	}
	r.text.SetText(text)

	r.attachments.RemoveAll()
	if len(msg.Attachments) > 0 {
		r.attachments.Add(widget.NewSeparator())
		for _, a := range msg.Attachments {
			r.attachments.Add(r.attachmentRow(sess, id, a))
		}
	}
	r.meta.Refresh()
	r.body.Refresh()
}

func (r *messageReader) attachmentRow(sess *account.Session, id string, a message.Attachment) fyne.CanvasObject {
	label := widget.NewLabel(attachmentLabel(a))
	label.Truncation = fyne.TextTruncateEllipsis
	save := widget.NewButton("Enregistrer…", func() { r.saveAttachment(sess, id, a) })
	return container.NewBorder(nil, nil, nil, save, label)
}

// saveAttachment écrit la pièce jointe, déchiffrée et décodée, à l'endroit
// choisi par l'utilisateur. Elle n'est jamais ouverte automatiquement.
func (r *messageReader) saveAttachment(sess *account.Session, id string, a message.Attachment) {
	win := r.c.win
	d := dialog.NewFileSave(func(w fyne.URIWriteCloser, err error) {
		if err != nil {
			dialog.ShowInformation("Enregistrement", userMessage(err), win)
			return
		}
		if w == nil {
			return // annulé
		}
		background(10*time.Minute,
			func(ctx context.Context) (struct{}, error) {
				err := sess.SaveAttachment(ctx, id, a.Part, w)
				if cerr := w.Close(); err == nil {
					err = cerr
				}
				if err != nil {
					storage.Delete(w.URI()) // pas de fichier incomplet
				}
				return struct{}{}, err
			},
			func(_ struct{}, err error) {
				if err != nil {
					dialog.ShowInformation("Enregistrement", userMessage(err), win)
				}
			})
	}, win)
	d.SetFileName(a.Filename)
	d.Show()
}

func convertAddresses(as []message.Address) []appsync.Address {
	out := make([]appsync.Address, len(as))
	for i, a := range as {
		out[i] = appsync.Address{Name: a.Name, Email: a.Email}
	}
	return out
}
