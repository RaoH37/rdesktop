package carbonio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/RaoH37/gosoap/v2/zimbraConnector"
	"github.com/RaoH37/gosoap/v2/zimbraMail"
)

// Types de réponse d'un message envoyé (MsgToSend.ReplyType).
const (
	ReplyTypeReply   = "r" // réponse
	ReplyTypeForward = "w" // transfert
)

// FaultTooLarge : pièce jointe refusée par le serveur d'upload (HTTP 413).
// Code propre à l'appli, au format des codes de faute.
const FaultTooLarge = "upload.TOO_LARGE"

// OutMessage est un message à envoyer, en texte brut.
type OutMessage struct {
	To, Cc, Bcc []Address
	Subject     string
	Text        string
	// OrigID et ReplyType (ReplyTypeReply, ReplyTypeForward) : message
	// auquel celui-ci répond, ou qu'il transfère (le serveur le marque).
	OrigID    string
	ReplyType string
	Files     []OutFile
	// SendUID : identifiant d'envoi (suid), le même à chaque essai : le
	// serveur ignore un nouvel envoi du même message (réponse perdue) et
	// renvoie le résultat du premier. Il ne retient que les 5 derniers de la
	// boîte, en mémoire.
	SendUID string
}

// OutFile est une pièce jointe : son contenu est lu par Open au moment de
// l'envoi (plusieurs fois si l'envoi est refait). Size est la taille exacte
// du contenu (envoyée au serveur d'upload).
type OutFile struct {
	Name        string
	ContentType string
	Size        int64
	Open        func() (io.ReadCloser, error)
}

// SendMessage envoie un message (SendMsgRequest, copie dans « Envoyés ») :
// chaque pièce jointe est d'abord envoyée au serveur d'upload (REST), puis
// référencée par son aid. Un nouvel envoi refait tout.
func (m *Mailbox) SendMessage(ctx context.Context, msg OutMessage) error {
	var emails []zimbraMail.EmailAddress
	add := func(t zimbraMail.EmailAddressType, list []Address) {
		for _, a := range list {
			emails = append(emails, zimbraMail.EmailAddress{Type: t, Address: a.Email, Personal: a.Name})
		}
	}
	add(zimbraMail.EmailAddressTo, msg.To)
	add(zimbraMail.EmailAddressCc, msg.Cc)
	add(zimbraMail.EmailAddressBcc, msg.Bcc)

	var aids []string
	for _, f := range msg.Files {
		aid, err := m.upload(ctx, f)
		if err != nil {
			return err
		}
		aids = append(aids, aid)
	}

	out := zimbraMail.NewMsgToSend(msg.Subject, msg.Text, "", emails...)
	if len(aids) > 0 {
		out.Attach = &zimbraMail.AttachmentsToSend{UploadIDs: strings.Join(aids, ",")}
	}
	out.OrigID, out.ReplyType = msg.OrigID, msg.ReplyType
	var opts func(*zimbraMail.SendMsgRequest)
	if msg.SendUID != "" {
		opts = func(r *zimbraMail.SendMsgRequest) { r.Content.SendUID = msg.SendUID }
	}
	if _, err := m.zm.WithContext(ctx).SendMsgRequest(out, opts); err != nil {
		return mapMailError(ctx, err)
	}
	return nil
}

// upload envoie une pièce jointe au serveur d'upload et renvoie son aid.
func (m *Mailbox) upload(ctx context.Context, f OutFile) (string, error) {
	r, err := f.Open()
	if err != nil {
		return "", fmt.Errorf("pièce jointe : %w", err)
	}
	defer r.Close()
	aid, err := m.zm.WithContext(ctx).UploadFile(f.Name, f.ContentType, &sizedReader{r: r, n: f.Size})
	if err != nil {
		var httpErr *zimbraConnector.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusRequestEntityTooLarge {
			return "", &ServerError{Code: FaultTooLarge, Err: err}
		}
		return "", mapMailError(ctx, err)
	}
	return aid, nil
}

// sizedReader annonce la taille restante (Len) : gosoap l'envoie alors en
// Content-Length au lieu d'un envoi par morceaux.
type sizedReader struct {
	r io.Reader
	n int64
}

func (s *sizedReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	s.n -= int64(n)
	return n, err
}

func (s *sizedReader) Len() int { return int(max(s.n, 0)) }
