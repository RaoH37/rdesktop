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

	subject, from, date *widget.Label
	toRow, ccRow        *recipientRow
	notice              *widget.Label
	attachments         *fyne.Container // pièces jointes, sous les destinataires
	ov                  *overlay        // infobulles des pièces jointes (nil : aucune)
	text                *widget.Label
	scroll              *container.Scroll
	hint                *widget.Label
	meta, body          *fyne.Container

	id string // message affiché ("" : aucun)
}

func newMessageReader(c *controller) *messageReader {
	r := &messageReader{
		c:       c,
		subject: widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		from:    widget.NewLabel(""), date: widget.NewLabel(""),
		notice:      widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Italic: true}),
		attachments: container.NewStack(),
		text:        widget.NewLabel(""),
		hint:        widget.NewLabelWithStyle("Sélectionnez un message.", fyne.TextAlignCenter, fyne.TextStyle{Italic: true}),
	}
	for _, l := range []*widget.Label{r.subject, r.from, r.notice} {
		l.Truncation = fyne.TextTruncateEllipsis
	}
	r.text.Wrapping = fyne.TextWrapWord
	r.text.Selectable = true // copier une partie du texte
	relayout := func() {
		r.meta.Refresh()
		r.body.Refresh()
	}
	r.toRow, r.ccRow = newRecipientRow("À", relayout), newRecipientRow("Cc", relayout)
	r.meta = container.NewVBox(
		r.subject,
		container.NewBorder(nil, nil, widget.NewLabel("De :"), r.date, r.from),
		r.toRow.row,
		r.ccRow.row,
		r.attachments,
		r.notice,
		widget.NewSeparator(),
	)
	// Le texte est au centre d'un Border : son retour à la ligne dispose de
	// toute la largeur et ne chevauche rien.
	r.scroll = container.NewVScroll(r.text)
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
	r.setAttachments(nil)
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
	r.toRow.set(h.To, true)
	r.setCc(h.Cc, true)
	r.date.SetText(fullDate(h.Date))
	r.text.SetText(h.Fragment)
	r.setAttachments(nil)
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

// setCc affiche les Cc, ou masque la ligne ; reset : nouveau message.
func (r *messageReader) setCc(cc []appsync.Address, reset bool) {
	r.ccRow.set(cc, reset)
	if len(cc) > 0 {
		r.ccRow.row.Show()
	} else {
		r.ccRow.row.Hide()
	}
}

// show affiche le message analysé. Les en-têtes du .eml complètent ceux de la
// base (À et Cc complets, date d'envoi).
func (r *messageReader) show(sess *account.Session, id string, msg *message.Message) {
	if len(msg.To) > 0 {
		r.toRow.set(convertAddresses(msg.To), false)
	}
	if len(msg.Cc) > 0 {
		r.setCc(convertAddresses(msg.Cc), false)
	}
	r.setNotice(readerNotice(msg))
	text := msg.Text
	if text == "" {
		text = "(message sans texte)"
	}
	r.text.SetText(text)

	chips := make([]fyne.CanvasObject, len(msg.Attachments))
	for i, a := range msg.Attachments {
		chips[i] = r.attachmentChip(sess, id, a)
	}
	r.setAttachments(chips)
	r.meta.Refresh()
	r.body.Refresh()
}

// setAttachments affiche les pièces jointes (une puce par pièce, à la ligne
// quand la largeur manque) sous les destinataires, ou masque la ligne.
func (r *messageReader) setAttachments(chips []fyne.CanvasObject) {
	if len(chips) == 0 {
		r.attachments.Objects = nil
		r.attachments.Hide()
		return
	}
	flow := &flowLayout{onHeight: func() {
		// Hors de la mise en page en cours : le parent la refait avec la
		// nouvelle hauteur.
		fyne.Do(func() {
			r.meta.Refresh()
			r.body.Refresh()
		})
	}}
	r.attachments.Objects = []fyne.CanvasObject{container.NewBorder(nil, nil,
		widget.NewLabel("PJ :"), nil, container.New(flow, chips...))}
	r.attachments.Show()
	r.attachments.Refresh()
}

// attachmentChip : une pièce jointe, nom (raccourci) et taille ; un clic
// propose de l'enregistrer, le survol donne le nom complet.
func (r *messageReader) attachmentChip(sess *account.Session, id string, a message.Attachment) fyne.CanvasObject {
	b := newTooltipButton(attachmentChipLabel(a), attachmentLabel(a)+" — cliquer pour enregistrer", r.ov,
		func() { r.saveAttachment(sess, id, a) })
	b.Icon = attachmentIcon(a.ContentType)
	b.Importance = widget.LowImportance
	return b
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
