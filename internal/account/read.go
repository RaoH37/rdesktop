package account

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/RaoH37/rdesktop/internal/applog"
	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/message"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// ErrBodyUnavailable : le contenu n'est pas stocké localement et le serveur
// est injoignable.
var ErrBodyUnavailable = errors.New("contenu non disponible hors ligne")

// OpenMessage lit et analyse le .eml d'un message : depuis le disque s'il y
// est, sinon téléchargé à la demande (puis conservé, chiffré).
func (s *Session) OpenMessage(ctx context.Context, id string) (*message.Message, error) {
	body, err := s.openBody(ctx, id)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	r := &errReader{r: body}
	msg, err := message.Parse(r)
	if r.err != nil {
		// Fichier altéré ou illisible : l'analyse MIME tolère les fins
		// abruptes, il ne faut pas afficher un contenu partiel sans le dire.
		return nil, fmt.Errorf("lecture du contenu: %w", r.err)
	}
	return msg, err
}

// SaveAttachment écrit dans w le contenu décodé de la partie part
// (message.Attachment.Part) du message id.
func (s *Session) SaveAttachment(ctx context.Context, id, part string, w io.Writer) error {
	body, err := s.openBody(ctx, id)
	if err != nil {
		return err
	}
	defer body.Close()
	r := &errReader{r: body}
	err = message.ExtractPart(r, part, w)
	if r.err != nil {
		return fmt.Errorf("lecture du contenu: %w", r.err)
	}
	return err
}

// MessageSource renvoie le .eml brut du message id (téléchargé à la demande
// comme pour OpenMessage), limité à ses limit premiers octets ; truncated :
// le message est plus long. Chaque bloc lu est authentifié par le
// déchiffrement : un .eml altéré dans la partie lue renvoie une erreur.
func (s *Session) MessageSource(ctx context.Context, id string, limit int64) (src []byte, truncated bool, err error) {
	body, err := s.openBody(ctx, id)
	if err != nil {
		return nil, false, err
	}
	defer body.Close()
	src, err = io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, false, fmt.Errorf("lecture du contenu: %w", err)
	}
	if int64(len(src)) > limit {
		return src[:limit], true, nil
	}
	return src, false, nil
}

func (s *Session) openBody(ctx context.Context, id string) (io.ReadCloser, error) {
	body, err := appsync.OpenBody(s.Vault, s.Account.MailDir, id)
	if !errors.Is(err, os.ErrNotExist) {
		return body, err
	}
	s.mu.Lock()
	engine := s.engine
	s.mu.Unlock()
	if engine == nil {
		return nil, ErrBodyUnavailable
	}
	start := time.Now()
	err = engine.FetchBody(ctx, id)
	attrs := []any{"msg_id", id, "ms", time.Since(start).Milliseconds()}
	if err != nil {
		s.log().Warn("téléchargement à la demande échoué", append(attrs, applog.Err(err))...)
	} else {
		s.log().Info("contenu téléchargé à la demande", attrs...)
	}
	if err != nil {
		if errors.Is(err, carbonio.ErrUnreachable) {
			return nil, fmt.Errorf("%w: %w", ErrBodyUnavailable, err)
		}
		return nil, err
	}
	return appsync.OpenBody(s.Vault, s.Account.MailDir, id)
}

// errReader retient la première erreur de lecture autre que io.EOF.
type errReader struct {
	r   io.Reader
	err error
}

func (e *errReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err != nil && err != io.EOF && e.err == nil {
		e.err = err
	}
	return n, err
}
