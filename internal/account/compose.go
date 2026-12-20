package account

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/message"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// Rédaction et envoi de messages, offline-first comme les autres actions :
// Send met le message dans la boîte d'envoi (base locale, pièces jointes
// copiées et chiffrées) et la synchronisation l'envoie (voir
// internal/sync/outgoing.go).

var (
	// ErrNoRecipient : message sans destinataire.
	ErrNoRecipient = errors.New("aucun destinataire")
	// ErrBadAddress : adresse illisible dans un champ de destinataires.
	ErrBadAddress = errors.New("adresse incorrecte")
)

// Compose est un message rédigé dans la fenêtre de rédaction.
type Compose struct {
	To, Cc, Bcc []appsync.Address
	Subject     string
	Text        string
	// OrigID et ReplyType (carbonio.ReplyTypeReply, ReplyTypeForward) :
	// message auquel il répond, ou qu'il transfère.
	OrigID    string
	ReplyType string
	Files     []string          // fichiers de l'ordinateur à joindre (chemins)
	Forward   []ForwardPart     // pièces jointes d'un message transféré
	Kept      []appsync.OutFile // pièces jointes déjà dans la boîte d'envoi (message refusé repris)
	Replace   int64             // message refusé de la boîte d'envoi qu'il remplace (0 : aucun)
}

// ForwardPart est une pièce jointe d'un message reçu, jointe au message
// rédigé (transfert) : son contenu est copié depuis le .eml à l'envoi.
type ForwardPart struct {
	MessageID   string
	Part        string
	Name        string
	ContentType string
	Size        int64
}

// Send met le message dans la boîte d'envoi puis lance la synchronisation.
// Les pièces jointes sont copiées tout de suite (chiffrées) : le fichier
// d'origine peut ensuite changer ou disparaître. Hors ligne, le message
// part à la prochaine connexion (sauf pièce jointe d'un message transféré
// dont le contenu n'est pas sur l'ordinateur : ErrBodyUnavailable).
func (s *Session) Send(ctx context.Context, c Compose) error {
	if len(c.To)+len(c.Cc)+len(c.Bcc) == 0 {
		return ErrNoRecipient
	}
	var old []appsync.OutFile
	if c.Replace > 0 {
		d, err := appsync.GetDraft(ctx, s.Mailbox, c.Replace)
		if err != nil {
			return err
		}
		old = d.Files
	}

	var added []appsync.OutFile
	save := func(f appsync.OutFile, err error) error {
		if err == nil {
			added = append(added, f)
		}
		return err
	}
	err := func() error {
		for _, path := range c.Files {
			if err := save(s.saveLocalFile(path)); err != nil {
				return err
			}
		}
		for _, p := range c.Forward {
			if err := save(s.saveForwardPart(ctx, p)); err != nil {
				return err
			}
		}
		return nil
	}()
	if err != nil {
		appsync.RemoveOutFiles(s.Account.MailDir, added)
		return err
	}

	d := appsync.Draft{
		To: c.To, Cc: c.Cc, Bcc: c.Bcc, Subject: c.Subject, Text: c.Text,
		OrigID: c.OrigID, ReplyType: c.ReplyType,
		Files: append(append([]appsync.OutFile(nil), c.Kept...), added...),
	}
	num, err := appsync.QueueDraft(ctx, s.Mailbox, d, c.Replace, time.Now().UnixMilli())
	if err != nil {
		appsync.RemoveOutFiles(s.Account.MailDir, added)
		return err
	}
	appsync.RemoveOutFiles(s.Account.MailDir, dropped(old, c.Kept))
	s.log().Info("message mis en boîte d'envoi", "outgoing", num, "files", len(d.Files),
		"reply_type", c.ReplyType, "replaces", c.Replace)
	s.SyncNow()
	return nil
}

// dropped : pièces jointes de old qui ne sont plus dans kept.
func dropped(old, kept []appsync.OutFile) []appsync.OutFile {
	var out []appsync.OutFile
	for _, f := range old {
		found := false
		for _, k := range kept {
			found = found || k.Store == f.Store
		}
		if !found {
			out = append(out, f)
		}
	}
	return out
}

// saveLocalFile copie un fichier de l'ordinateur dans la boîte d'envoi.
func (s *Session) saveLocalFile(path string) (appsync.OutFile, error) {
	in, err := os.Open(path)
	if err != nil {
		return appsync.OutFile{}, fmt.Errorf("pièce jointe %s : %w", filepath.Base(path), err)
	}
	defer in.Close()
	f, err := appsync.SaveOutFile(s.Vault, s.Account.MailDir, func(w io.Writer) error {
		_, err := io.Copy(w, in)
		return err
	})
	if err != nil {
		return f, fmt.Errorf("pièce jointe %s : %w", filepath.Base(path), err)
	}
	f.Name = filepath.Base(path)
	f.ContentType = mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	return f, nil
}

// saveForwardPart copie dans la boîte d'envoi une pièce jointe d'un message
// reçu (depuis son .eml, téléchargé au besoin).
func (s *Session) saveForwardPart(ctx context.Context, p ForwardPart) (appsync.OutFile, error) {
	f, err := appsync.SaveOutFile(s.Vault, s.Account.MailDir, func(w io.Writer) error {
		return s.SaveAttachment(ctx, p.MessageID, p.Part, w)
	})
	if err != nil {
		return f, fmt.Errorf("pièce jointe %s : %w", p.Name, err)
	}
	f.Name, f.ContentType = p.Name, p.ContentType
	return f, nil
}

// Outbox renvoie la boîte d'envoi : messages en attente, et refusés par le
// serveur (Failed, à corriger ou abandonner).
func (s *Session) Outbox(ctx context.Context) ([]appsync.Outgoing, error) {
	return appsync.ListOutgoing(ctx, s.Mailbox)
}

// DiscardOutgoing abandonne un message de la boîte d'envoi (refusé par le
// serveur) et efface ses pièces jointes.
func (s *Session) DiscardOutgoing(ctx context.Context, num int64) error {
	d, err := appsync.GetDraft(ctx, s.Mailbox, num)
	if err != nil {
		return err
	}
	if err := s.Mailbox.DeleteOutgoing(ctx, num); err != nil {
		return err
	}
	appsync.RemoveOutFiles(s.Account.MailDir, d.Files)
	s.log().Info("message de la boîte d'envoi abandonné", "outgoing", num)
	return nil
}

// ComposeFromOutgoing reprend un message de la boîte d'envoi pour le
// corriger : l'envoyer de nouveau le remplace.
func ComposeFromOutgoing(o appsync.Outgoing) Compose {
	d := o.Draft
	return Compose{
		To: d.To, Cc: d.Cc, Bcc: d.Bcc, Subject: d.Subject, Text: d.Text,
		OrigID: d.OrigID, ReplyType: d.ReplyType, Kept: d.Files, Replace: o.Num,
	}
}

// ReplyCompose prépare la réponse à orig (message origID) : à l'adresse de
// réponse (Reply-To) ou à l'expéditeur ; all : aussi aux autres
// destinataires, en copie, sauf self (adresse du compte). Le texte d'origine
// est cité sous la réponse.
func ReplyCompose(orig *message.Message, origID string, all bool, self string) Compose {
	seen := map[string]bool{strings.ToLower(self): true}
	pick := func(list []message.Address) []appsync.Address {
		var out []appsync.Address
		for _, a := range list {
			key := strings.ToLower(a.Email)
			if a.Email == "" || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, appsync.Address{Name: a.Name, Email: a.Email})
		}
		return out
	}
	to := orig.ReplyTo
	if len(to) == 0 {
		to = orig.From
	}
	c := Compose{
		To:        pick(to),
		Subject:   prefixSubject("Re: ", orig.Subject, "re:"),
		OrigID:    origID,
		ReplyType: carbonio.ReplyTypeReply,
	}
	if len(c.To) == 0 { // réponse à un de ses propres messages
		c.To = pick(orig.To)
	}
	if all {
		c.Cc = pick(append(append([]message.Address(nil), orig.To...), orig.Cc...))
	}
	if strings.TrimSpace(orig.Text) == "" { // contenu indisponible : rien à citer
		return c
	}
	var b strings.Builder
	b.WriteString("\n\n")
	if when := quoteDate(orig.Date); when != "" {
		fmt.Fprintf(&b, "Le %s, %s a écrit :\n", when, FormatAddresses(convertAddresses(orig.From)))
	} else {
		fmt.Fprintf(&b, "%s a écrit :\n", FormatAddresses(convertAddresses(orig.From)))
	}
	for _, line := range strings.Split(strings.TrimRight(orig.Text, "\n"), "\n") {
		if line == "" {
			b.WriteString(">\n")
		} else {
			b.WriteString("> " + line + "\n")
		}
	}
	c.Text = b.String()
	return c
}

// HeaderMessage : message réduit à ses en-têtes (contenu pas encore
// téléchargé, hors ligne), pour y répondre sans citer le texte.
func HeaderMessage(h appsync.Header) *message.Message {
	conv := func(list []appsync.Address) []message.Address {
		out := make([]message.Address, 0, len(list))
		for _, a := range list {
			out = append(out, message.Address{Name: a.Name, Email: a.Email})
		}
		return out
	}
	return &message.Message{
		Subject: h.Subject, Date: h.Date,
		From: conv([]appsync.Address{h.From}), To: conv(h.To), Cc: conv(h.Cc),
	}
}

// ForwardCompose prépare le transfert de orig (message origID) : en-têtes et
// texte d'origine dans le corps, pièces jointes reprises (sauf les images
// intégrées au corps).
func ForwardCompose(orig *message.Message, origID string) Compose {
	c := Compose{
		Subject:   prefixSubject("Fwd: ", orig.Subject, "fwd:", "tr:"),
		OrigID:    origID,
		ReplyType: carbonio.ReplyTypeForward,
	}
	var b strings.Builder
	b.WriteString("\n\n-------- Message transféré --------\n")
	fmt.Fprintf(&b, "Objet : %s\n", orig.Subject)
	if when := quoteDate(orig.Date); when != "" {
		fmt.Fprintf(&b, "Date : %s\n", when)
	}
	fmt.Fprintf(&b, "De : %s\n", FormatAddresses(convertAddresses(orig.From)))
	if len(orig.To) > 0 {
		fmt.Fprintf(&b, "À : %s\n", FormatAddresses(convertAddresses(orig.To)))
	}
	if len(orig.Cc) > 0 {
		fmt.Fprintf(&b, "Cc : %s\n", FormatAddresses(convertAddresses(orig.Cc)))
	}
	b.WriteString("\n" + orig.Text)
	c.Text = b.String()
	for _, a := range orig.Attachments {
		if a.Inline {
			continue
		}
		c.Forward = append(c.Forward, ForwardPart{
			MessageID: origID, Part: a.Part, Name: a.Filename, ContentType: a.ContentType, Size: a.Size,
		})
	}
	return c
}

// prefixSubject ajoute prefix à l'objet, sauf s'il commence déjà par l'un
// des préfixes already (casse ignorée).
func prefixSubject(prefix, subject string, already ...string) string {
	lower := strings.ToLower(strings.TrimSpace(subject))
	for _, p := range already {
		if strings.HasPrefix(lower, p) {
			return strings.TrimSpace(subject)
		}
	}
	return prefix + strings.TrimSpace(subject)
}

func quoteDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("02/01/2006 à 15:04")
}

func convertAddresses(list []message.Address) []appsync.Address {
	out := make([]appsync.Address, 0, len(list))
	for _, a := range list {
		out = append(out, appsync.Address{Name: a.Name, Email: a.Email})
	}
	return out
}

// FormatAddresses écrit des adresses pour un champ de saisie :
// « Nom <adresse> », séparées par des virgules ; le nom est entre
// guillemets s'il contient un caractère spécial.
func FormatAddresses(list []appsync.Address) string {
	parts := make([]string, 0, len(list))
	for _, a := range list {
		name := strings.TrimSpace(a.Name)
		switch {
		case name == "" || strings.EqualFold(name, a.Email):
			parts = append(parts, a.Email)
		case strings.ContainsAny(name, `,;<>"@()[]:\`):
			name = strings.ReplaceAll(strings.ReplaceAll(name, `\`, `\\`), `"`, `\"`)
			parts = append(parts, `"`+name+`" <`+a.Email+`>`)
		default:
			parts = append(parts, name+" <"+a.Email+">")
		}
	}
	return strings.Join(parts, ", ")
}

// ParseAddresses lit un champ de destinataires : adresses séparées par des
// virgules ou des points-virgules, « Nom <adresse> » ou adresse seule.
// Champ vide : nil. Adresse illisible : ErrBadAddress, qui la cite.
func ParseAddresses(s string) ([]appsync.Address, error) {
	var out []appsync.Address
	for _, item := range splitAddresses(s) {
		a, err := mail.ParseAddress(item)
		if err != nil {
			return nil, fmt.Errorf("%w : %s", ErrBadAddress, item)
		}
		out = append(out, appsync.Address{Name: a.Name, Email: a.Address})
	}
	return out, nil
}

// splitAddresses coupe aux virgules et points-virgules hors des guillemets
// et des chevrons ; les morceaux vides sont ignorés.
func splitAddresses(s string) []string {
	var out []string
	var cur strings.Builder
	quoted, angle, escaped := false, false, false
	flush := func() {
		if item := strings.TrimSpace(cur.String()); item != "" {
			out = append(out, item)
		}
		cur.Reset()
	}
	for _, r := range s {
		switch {
		case escaped:
			escaped = false
		case r == '\\' && quoted:
			escaped = true
		case r == '"':
			quoted = !quoted
		case r == '<' && !quoted:
			angle = true
		case r == '>' && !quoted:
			angle = false
		case (r == ',' || r == ';') && !quoted && !angle:
			flush()
			continue
		}
		cur.WriteRune(r)
	}
	flush()
	return out
}
