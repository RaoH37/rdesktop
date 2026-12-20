package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/account"
	"github.com/RaoH37/rdesktop/internal/carbonio"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// composer : fenêtre de rédaction d'un message (nouveau, réponse, transfert,
// ou message refusé par le serveur repris pour être corrigé). « Envoyer » le
// met dans la boîte d'envoi (account.Session.Send) : il part avec la
// synchronisation, hors ligne à la prochaine connexion.
type composer struct {
	c    *controller
	sess *account.Session
	win  fyne.Window
	base account.Compose // OrigID, ReplyType, Replace

	to, cc, bcc, subject, body *composeEntry

	files   []string              // fichiers de l'ordinateur
	forward []account.ForwardPart // pièces jointes du message transféré
	kept    []appsync.OutFile     // pièces jointes d'un message refusé repris
	attach  *fyne.Container       // puces des pièces jointes
	content *fyne.Container

	send     *widget.Button
	snapshot string // état initial, pour savoir s'il y a des changements
	sending  bool
	done     bool   // envoyé, ou fenêtre fermée sans question
	afterTry func() // tests : appelé à la fin d'un envoi (réussi ou non)
}

// openComposer ouvre une fenêtre de rédaction préremplie par init. notice :
// avertissement affiché en haut (message refusé par le serveur).
func (c *controller) openComposer(sess *account.Session, init account.Compose, notice string) *composer {
	w := c.app.NewWindow(composeTitle(init.Subject))
	k := &composer{c: c, sess: sess, win: w, base: init,
		files: init.Files, forward: init.Forward, kept: init.Kept}

	k.to = newComposeEntry(false, k.trySend)
	k.cc = newComposeEntry(false, k.trySend)
	k.bcc = newComposeEntry(false, k.trySend)
	k.subject = newComposeEntry(false, k.trySend)
	k.body = newComposeEntry(true, k.trySend)
	k.body.Wrapping = fyne.TextWrapWord
	for _, e := range []*composeEntry{k.to, k.cc, k.bcc} {
		e.SetPlaceHolder("Nom <adresse>, autre@exemple…")
	}
	k.to.SetText(account.FormatAddresses(init.To))
	k.cc.SetText(account.FormatAddresses(init.Cc))
	k.bcc.SetText(account.FormatAddresses(init.Bcc))
	k.subject.SetText(init.Subject)
	k.body.SetText(init.Text)
	k.subject.OnChanged = func(s string) { w.SetTitle(composeTitle(s)) }

	k.send = widget.NewButtonWithIcon("Envoyer", theme.MailSendIcon(), k.trySend)
	k.send.Importance = widget.HighImportance
	attachBtn := widget.NewButtonWithIcon("Joindre un fichier…", theme.MailAttachmentIcon(), k.pickFile)
	toolbar := container.NewHBox(k.send, attachBtn, layout.NewSpacer(),
		widget.NewLabelWithStyle(sendShortcutHint(runtime.GOOS), fyne.TextAlignTrailing, fyne.TextStyle{Italic: true}))

	form := widget.NewForm(
		widget.NewFormItem("De", widget.NewLabel(sess.Account.Email)),
		widget.NewFormItem("À", k.to),
		widget.NewFormItem("Cc", k.cc),
		widget.NewFormItem("Cci", k.bcc),
		widget.NewFormItem("Objet", k.subject),
	)
	k.attach = container.NewStack()
	head := container.NewVBox(toolbar)
	if notice != "" {
		warn := widget.NewLabelWithStyle(notice, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
		warn.Importance = widget.DangerImportance
		head.Add(warn)
	}
	head.Add(widget.NewSeparator())
	head.Add(form)
	head.Add(k.attach)
	k.content = container.NewBorder(head, nil, nil, nil, k.body)
	k.refreshAttachments()
	w.SetContent(k.content)

	// Raccourci aussi quand aucun champ n'a le focus.
	for _, key := range []fyne.KeyName{fyne.KeyReturn, fyne.KeyEnter} {
		w.Canvas().AddShortcut(&desktop.CustomShortcut{KeyName: key, Modifier: fyne.KeyModifierShortcutDefault},
			func(fyne.Shortcut) { k.trySend() })
	}
	// Fichiers glissés depuis le gestionnaire de fichiers.
	w.SetOnDropped(func(_ fyne.Position, uris []fyne.URI) {
		for _, u := range uris {
			k.addFile(u)
		}
	})
	w.SetCloseIntercept(k.askClose)
	w.SetOnClosed(func() { c.composers = slices.DeleteFunc(c.composers, func(x *composer) bool { return x == k }) })
	c.composers = append(c.composers, k)

	k.snapshot = k.state()
	w.Resize(fyne.NewSize(760, 620))
	w.Show()
	switch {
	case len(init.To) == 0:
		w.Canvas().Focus(k.to)
	default:
		w.Canvas().Focus(k.body)
		k.body.CursorRow, k.body.CursorColumn = 0, 0
		k.body.Refresh()
	}
	return k
}

// sendShortcutHint : rappel du raccourci d'envoi.
func sendShortcutHint(goos string) string {
	if goos == "darwin" {
		return "Cmd+Entrée pour envoyer"
	}
	return "Ctrl+Entrée pour envoyer"
}

// composeTitle : titre de la fenêtre d'après l'objet.
func composeTitle(subject string) string {
	if s := strings.TrimSpace(subject); s != "" {
		return s
	}
	return "Nouveau message"
}

// state résume le contenu de la fenêtre (changé depuis l'ouverture ?).
func (k *composer) state() string {
	return strings.Join([]string{k.to.Text, k.cc.Text, k.bcc.Text, k.subject.Text, k.body.Text,
		fmt.Sprint(len(k.files), len(k.forward), len(k.kept))}, "\x00")
}

// message lit les champs. Adresse illisible : account.ErrBadAddress.
func (k *composer) message() (account.Compose, error) {
	m := k.base
	var err error
	if m.To, err = account.ParseAddresses(k.to.Text); err != nil {
		return m, err
	}
	if m.Cc, err = account.ParseAddresses(k.cc.Text); err != nil {
		return m, err
	}
	if m.Bcc, err = account.ParseAddresses(k.bcc.Text); err != nil {
		return m, err
	}
	m.Subject, m.Text = strings.TrimSpace(k.subject.Text), k.body.Text
	m.Files, m.Forward, m.Kept = k.files, k.forward, k.kept
	return m, nil
}

// trySend vérifie le message, demande confirmation s'il n'a pas d'objet,
// puis l'envoie.
func (k *composer) trySend() {
	if k.sending || k.done {
		return
	}
	m, err := k.message()
	if err == nil && len(m.To)+len(m.Cc)+len(m.Bcc) == 0 {
		err = account.ErrNoRecipient
	}
	if err != nil {
		dialog.ShowInformation("Envoi impossible", composeError(err), k.win)
		return
	}
	if m.Subject == "" {
		dialog.ShowConfirm("Message sans objet", "Ce message n'a pas d'objet. L'envoyer quand même ?",
			func(ok bool) {
				if ok {
					k.doSend(m)
				}
			}, k.win)
		return
	}
	k.doSend(m)
}

func (k *composer) doSend(m account.Compose) {
	k.sending = true
	k.send.Disable()
	k.send.SetText("Envoi…")
	sess := k.sess
	// Copie des pièces jointes (chiffrées), éventuellement téléchargées
	// depuis le serveur pour un transfert : délai large.
	background(5*time.Minute, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, sess.Send(ctx, m)
	}, func(_ struct{}, err error) {
		if k.afterTry != nil {
			defer k.afterTry()
		}
		k.sending = false
		if err != nil {
			k.send.SetText("Envoyer")
			k.send.Enable()
			dialog.ShowInformation("Envoi impossible", composeError(err), k.win)
			return
		}
		k.done = true
		k.win.Close()
		if h := k.c.home; h != nil && h.sess == sess {
			h.checkOutbox()
		}
	})
}

// composeError : message d'une erreur de saisie ou de mise en boîte d'envoi.
func composeError(err error) string {
	switch {
	case errors.Is(err, account.ErrNoRecipient):
		return "Indiquez au moins un destinataire (À, Cc ou Cci)."
	case errors.Is(err, account.ErrBadAddress):
		return "Adresse incorrecte : " + strings.TrimPrefix(err.Error(), account.ErrBadAddress.Error()+" : ") +
			"\nFormat attendu : adresse@exemple.fr ou Nom <adresse@exemple.fr>, séparées par des virgules."
	case errors.Is(err, account.ErrBodyUnavailable):
		return "Les pièces jointes du message transféré ne sont pas sur cet ordinateur et le serveur est injoignable.\n" +
			"Réessayez une fois en ligne, ou retirez ces pièces jointes."
	}
	return userMessage(err)
}

// askClose : fermeture de la fenêtre. Sans changement, elle se ferme ; sinon
// l'utilisateur confirme l'abandon (pas encore de brouillons). Un message
// refusé repris peut aussi être gardé dans la boîte d'envoi pour plus tard.
func (k *composer) askClose() {
	if k.done || k.sending {
		if k.done {
			k.win.Close()
		}
		return
	}
	failed := k.base.Replace > 0
	if !failed && k.state() == k.snapshot {
		k.done = true
		k.win.Close()
		return
	}
	var d dialog.Dialog
	discard := widget.NewButtonWithIcon("Abandonner le message", theme.DeleteIcon(), func() {
		d.Hide()
		k.discard()
	})
	discard.Importance = widget.DangerImportance
	buttons := []fyne.CanvasObject{widget.NewButton("Continuer la rédaction", func() { d.Hide() })}
	text := "Ce message n'a pas été envoyé. L'abandonner ?"
	if failed {
		text = "Ce message n'a pas pu être envoyé.\nLe garder dans la boîte d'envoi pour plus tard, ou l'abandonner ?\n" +
			"(Les modifications faites dans cette fenêtre ne sont pas gardées.)"
		buttons = append(buttons, widget.NewButton("Garder pour plus tard", func() {
			d.Hide()
			if h := k.c.home; h != nil && h.sess == k.sess {
				h.keptFailed[k.base.Replace] = true
			}
			k.done = true
			k.win.Close()
		}))
	}
	buttons = append(buttons, discard)
	d = dialog.NewCustomWithoutButtons("Fermer", container.NewVBox(widget.NewLabel(text),
		container.NewHBox(buttons...)), k.win)
	d.Show()
}

// discard abandonne le message (et le retire de la boîte d'envoi s'il y
// était, refusé), puis ferme la fenêtre.
func (k *composer) discard() {
	k.done = true
	num, sess := k.base.Replace, k.sess
	k.win.Close()
	if num == 0 {
		return
	}
	background(10*time.Second, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, sess.DiscardOutgoing(ctx, num)
	}, func(_ struct{}, err error) {
		h := k.c.home
		if err != nil && h != nil && h.sess == sess {
			dialog.ShowInformation("Boîte d'envoi", userMessage(err), k.c.win)
		}
		if h != nil && h.sess == sess {
			h.checkOutbox()
		}
	})
}

// closeNow ferme la fenêtre sans rien demander (session fermée).
func (k *composer) closeNow() {
	k.done = true
	k.win.Close()
}

// pickFile : « Joindre un fichier… ».
func (k *composer) pickFile() {
	d := dialog.NewFileOpen(func(r fyne.URIReadCloser, err error) {
		if err != nil || r == nil {
			return
		}
		r.Close()
		k.addFile(r.URI())
	}, k.win)
	d.Resize(k.win.Canvas().Size())
	d.Show()
}

// addFile joint un fichier de l'ordinateur (copié à l'envoi).
func (k *composer) addFile(u fyne.URI) {
	if u == nil || u.Scheme() != "file" {
		dialog.ShowInformation("Pièce jointe", "Seuls les fichiers de l'ordinateur peuvent être joints.", k.win)
		return
	}
	path := u.Path()
	if slices.Contains(k.files, path) {
		return
	}
	k.files = append(k.files, path)
	k.refreshAttachments()
}

// refreshAttachments redessine les puces des pièces jointes.
func (k *composer) refreshAttachments() {
	var chips []fyne.CanvasObject
	for i, p := range k.files {
		chips = append(chips, composeChip(filepath.Base(p), "", -1, func() {
			k.files = slices.Delete(slices.Clone(k.files), i, i+1)
			k.refreshAttachments()
		}))
	}
	for i, p := range k.forward {
		chips = append(chips, composeChip(p.Name, p.ContentType, p.Size, func() {
			k.forward = slices.Delete(slices.Clone(k.forward), i, i+1)
			k.refreshAttachments()
		}))
	}
	for i, f := range k.kept {
		chips = append(chips, composeChip(f.Name, f.ContentType, f.Size, func() {
			k.kept = slices.Delete(slices.Clone(k.kept), i, i+1)
			k.refreshAttachments()
		}))
	}
	if len(chips) == 0 {
		k.attach.Objects = nil
		k.attach.Hide()
	} else {
		flow := &flowLayout{onHeight: func() { fyne.Do(func() { k.content.Refresh() }) }}
		k.attach.Objects = []fyne.CanvasObject{container.NewBorder(nil, nil,
			widget.NewLabel("PJ :"), nil, container.New(flow, chips...))}
		k.attach.Show()
	}
	k.attach.Refresh()
	if k.content != nil {
		k.content.Refresh()
	}
}

// composeChip : puce d'une pièce jointe, avec un bouton pour la retirer.
// size < 0 : inconnue (fichier lu à l'envoi).
func composeChip(name, contentType string, size int64, remove func()) fyne.CanvasObject {
	label := name
	if r := []rune(label); len(r) > maxChipName {
		keep := maxChipName - 1
		tail := keep / 3
		label = string(r[:keep-tail]) + "…" + string(r[len(r)-tail:])
	}
	if size >= 0 {
		label += " (" + humanSize(size) + ")"
	}
	if contentType == "" {
		contentType = mimeByName(name)
	}
	rm := widget.NewButtonWithIcon("", theme.CancelIcon(), remove)
	rm.Importance = widget.LowImportance
	return container.NewHBox(widget.NewIcon(attachmentIcon(contentType)), widget.NewLabel(label), rm)
}

// mimeByName : type MIME d'après l'extension (icône de la puce).
func mimeByName(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp":
		return "image/x"
	case ".mp3", ".ogg", ".wav", ".flac", ".m4a":
		return "audio/x"
	case ".mp4", ".mkv", ".webm", ".avi", ".mov":
		return "video/x"
	case ".txt", ".csv", ".md", ".log":
		return "text/plain"
	}
	return ""
}

// composeEntry : champ de la fenêtre de rédaction ; Ctrl+Entrée (Cmd+Entrée
// sous macOS) envoie le message (le champ qui a le focus reçoit les
// raccourcis avant la fenêtre).
type composeEntry struct {
	widget.Entry
	onSend func()
}

func newComposeEntry(multiLine bool, onSend func()) *composeEntry {
	e := &composeEntry{onSend: onSend}
	e.MultiLine = multiLine
	e.ExtendBaseWidget(e)
	return e
}

func (e *composeEntry) TypedShortcut(s fyne.Shortcut) {
	if isSendShortcut(s) {
		e.onSend()
		return
	}
	e.Entry.TypedShortcut(s)
}

func isSendShortcut(s fyne.Shortcut) bool {
	cs, ok := s.(*desktop.CustomShortcut)
	return ok && (cs.KeyName == fyne.KeyReturn || cs.KeyName == fyne.KeyEnter) &&
		cs.Modifier == fyne.KeyModifierShortcutDefault
}

// failureText : raison du refus d'un message par le serveur (code de faute).
func failureText(cause string) string {
	switch cause {
	case "mail.SEND_ABORTED_ADDRESS_FAILURE", "mail.SEND_PARTIAL_ADDRESS_FAILURE":
		return "une adresse a été refusée par le serveur"
	case "mail.QUOTA_EXCEEDED":
		return "votre boîte est pleine"
	case "mail.MESSAGE_TOO_BIG", carbonio.FaultTooLarge:
		return "le message ou une pièce jointe est trop volumineux"
	case "not_found":
		return "le message d'origine n'existe plus sur le serveur"
	case "":
		return "refusé par le serveur"
	}
	return "refusé par le serveur (" + cause + ")"
}
