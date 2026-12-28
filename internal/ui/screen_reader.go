package ui

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"strings"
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

	subject, date *widget.Label
	fromRow       *recipientRow
	toRow, ccRow  *recipientRow
	notice        *widget.Label
	attachments   *fyne.Container // pièces jointes, sous les destinataires
	ov            *overlay        // infobulles des pièces jointes (nil : aucune)
	// onAddress : loupe d'un badge de destinataire (recherche de l'adresse).
	onAddress func(appsync.Address)
	// domain, domainColor : domaine du compte et couleur de ses badges
	// (account.Session.DomainColor), relus à l'ouverture d'un message.
	domain, domainColor string
	text                *widget.Label    // corps sélectionnable (sans liens)
	rich                *widget.RichText // corps avec liens cliquables
	linkMode            *widget.Button   // bascule liens / sélection du texte
	scroll              *container.Scroll
	hint                *widget.Label
	meta, body          *fyne.Container

	id string // message affiché ("" : aucun)
	// Corps affiché et ses liens ; links : préférence du compte
	// (account.Session.ClickableLinks) ; selecting : l'utilisateur a demandé
	// le texte sélectionnable pour ce message.
	bodyText  string
	bodyLinks []message.Link
	links     bool
	selecting bool
}

func newMessageReader(c *controller) *messageReader {
	r := &messageReader{
		c:           c,
		subject:     widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		date:        widget.NewLabel(""),
		notice:      widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Italic: true}),
		attachments: container.NewStack(),
		text:        widget.NewLabel(""),
		rich:        widget.NewRichText(),
		hint:        widget.NewLabelWithStyle("Sélectionnez un message.", fyne.TextAlignCenter, fyne.TextStyle{Italic: true}),
	}
	for _, l := range []*widget.Label{r.subject, r.notice} {
		l.Truncation = fyne.TextTruncateEllipsis
	}
	r.text.Wrapping = fyne.TextWrapWord
	r.text.Selectable = true // copier une partie du texte
	r.rich.Wrapping = fyne.TextWrapWord
	r.rich.Hide()
	r.linkMode = widget.NewButton("", func() {
		r.selecting = !r.selecting
		r.renderBody()
	})
	r.linkMode.Importance = widget.LowImportance
	r.linkMode.Hide()
	relayout := func() {
		r.meta.Refresh()
		r.body.Refresh()
	}
	search := func(a appsync.Address) {
		if r.onAddress != nil {
			r.onAddress(a)
		}
	}
	r.fromRow = newRecipientRow("De", relayout, search)
	r.toRow, r.ccRow = newRecipientRow("À", relayout, search), newRecipientRow("Cc", relayout, search)
	for _, row := range []*recipientRow{r.fromRow, r.toRow, r.ccRow} {
		row.accent = r.accent
	}
	r.meta = container.NewVBox(
		r.subject,
		container.NewBorder(nil, nil, nil, r.date, r.fromRow.row),
		r.toRow.row,
		r.ccRow.row,
		r.attachments,
		r.notice,
		container.NewHBox(r.linkMode),
		widget.NewSeparator(),
	)
	// Le texte est au centre d'un Border : son retour à la ligne dispose de
	// toute la largeur et ne chevauche rien.
	r.scroll = container.NewVScroll(container.NewStack(r.text, r.rich))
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
	r.setBody("", nil)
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
	r.setAccent(sess)
	r.subject.SetText(listSubject(h))
	r.fromRow.set(fromAddresses(h.From), true)
	r.toRow.set(h.To, true)
	r.ccRow.set(h.Cc, true)
	r.date.SetText(fullDate(h.Date))
	r.links, r.selecting = sess != nil && sess.ClickableLinks(), false
	r.setBody(h.Fragment, nil)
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

// setAccent relit le domaine du compte et la couleur de ses badges.
func (r *messageReader) setAccent(sess *account.Session) {
	r.domain, r.domainColor = "", ""
	if sess != nil {
		r.domain, r.domainColor = sess.Domain(), sess.DomainColor()
	}
}

// accent : couleur du badge de a ; celle du compte si a est du même domaine
// que lui, sinon aucune.
func (r *messageReader) accent(a appsync.Address) color.Color {
	if r.domain == "" || !strings.EqualFold(account.EmailDomain(a.Email), r.domain) {
		return nil
	}
	if c, ok := parseFolderColor(r.domainColor); ok {
		return c
	}
	return nil
}

// refreshAccent : couleur des badges changée (Propriétés du compte) ; les
// lignes affichées sont redessinées, sans se replier.
func (r *messageReader) refreshAccent(sess *account.Session) {
	r.setAccent(sess)
	for _, row := range []*recipientRow{r.fromRow, r.toRow, r.ccRow} {
		row.set(row.addrs, false)
	}
	r.meta.Refresh()
}

// fromAddresses : l'expéditeur, sous forme de liste (vide s'il est inconnu).
func fromAddresses(a appsync.Address) []appsync.Address {
	if a == (appsync.Address{}) {
		return nil
	}
	return []appsync.Address{a}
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

// show affiche le message analysé. Les en-têtes du .eml complètent ceux de la
// base (À et Cc complets, date d'envoi).
func (r *messageReader) show(sess *account.Session, id string, msg *message.Message) {
	if len(msg.To) > 0 {
		r.toRow.set(convertAddresses(msg.To), false)
	}
	if len(msg.Cc) > 0 {
		r.ccRow.set(convertAddresses(msg.Cc), false)
	}
	r.setNotice(readerNotice(msg))
	text := msg.Text
	if text == "" {
		text = "(message sans texte)"
	}
	r.setBody(text, msg.Links)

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

// setBody affiche le corps text ; ses liens sont cliquables si le compte le
// demande (sinon, texte sélectionnable comme sans l'option).
func (r *messageReader) setBody(text string, links []message.Link) {
	r.bodyText, r.bodyLinks = text, links
	r.renderBody()
}

// renderBody : liens cliquables (RichText) ou texte sélectionnable (Label),
// selon la préférence du compte et le bouton du lecteur.
func (r *messageReader) renderBody() {
	withLinks := r.links && len(r.bodyLinks) > 0
	if withLinks && !r.selecting {
		r.rich.Segments = linkSegments(r.bodyText, r.bodyLinks, r.c.confirmLink)
		r.rich.Refresh()
		r.text.SetText("")
		r.text.Hide()
		r.rich.Show()
	} else {
		r.rich.Segments = nil
		r.rich.Hide()
		r.text.SetText(r.bodyText)
		r.text.Show()
	}
	switch {
	case !withLinks:
		r.linkMode.Hide()
	case r.selecting:
		r.linkMode.SetText("Afficher les liens")
		r.linkMode.Show()
	default:
		r.linkMode.SetText("Sélectionner le texte")
		r.linkMode.Show()
	}
	r.meta.Refresh()
	r.body.Refresh()
}

// refreshLinks : préférence des liens changée (Propriétés du compte) ; le
// message affiché suit tout de suite.
func (r *messageReader) refreshLinks(sess *account.Session) {
	on := sess != nil && sess.ClickableLinks()
	if on == r.links {
		return
	}
	r.links, r.selecting = on, false
	r.renderBody()
}
