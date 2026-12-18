// Package carbonio est la fine couche entre l'appli et la lib gosoap.
//
// Il traduit les réponses et fautes SOAP en types et erreurs propres à
// l'appli, pour que le reste du code ne dépende pas directement de gosoap
// (et puisse être testé avec un faux client).
package carbonio

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/RaoH37/gosoap/v2/zimbraConnector"
	"github.com/RaoH37/gosoap/v2/zmailbox"
)

var (
	// ErrBadCredentials : email ou mot de passe refusé par le serveur.
	ErrBadCredentials = errors.New("identifiants refusés par le serveur")
	// ErrUnreachable : serveur injoignable, ou URL SOAP incorrecte.
	ErrUnreachable = errors.New("serveur injoignable ou URL SOAP incorrecte")
	// ErrNoToken : authentification sans token en retour. Cas attendu d'un
	// compte protégé par 2FA, pas encore géré.
	ErrNoToken = errors.New("le serveur n'a pas renvoyé de token (2FA activée ? non gérée pour l'instant)")
)

// Codes de faute Zimbra utilisés.
const faultAuthFailed = "account.AUTH_FAILED"

// Token est un token d'authentification Carbonio.
type Token struct {
	Raw       string
	ExpiresAt time.Time
}

// Client crée les connexions gosoap. La valeur zéro est utilisable.
type Client struct {
	HTTP    *http.Client  // nil : client par défaut de gosoap
	Timeout time.Duration // 0 : 20 s
}

// Login s'authentifie par mot de passe et renvoie le token.
func (c *Client) Login(ctx context.Context, soapURL, email, password string) (Token, error) {
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 20 * time.Second
	}
	opts := []zmailbox.ZMailboxOption{
		zmailbox.WithAccountByName(email),
		zmailbox.WithPassword(password),
		zmailbox.WithUserAgent("monapp"),
		zmailbox.WithTimeout(timeout),
	}
	if c.HTTP != nil {
		opts = append(opts, zmailbox.WithHTTPClient(c.HTTP))
	}

	resp, err := zmailbox.New(soapURL, opts...).WithContext(ctx).AuthRequestByPassword()
	if err != nil {
		return Token{}, mapError(ctx, err)
	}
	if len(resp.Content.TOKEN) == 0 || resp.Content.TOKEN[0].Content == "" {
		return Token{}, ErrNoToken
	}
	// lifetime est en millisecondes.
	expires := time.Now().Add(time.Duration(resp.Content.Lifetime) * time.Millisecond)
	return Token{Raw: resp.Content.TOKEN[0].Content, ExpiresAt: expires}, nil
}

// mapError convertit une erreur gosoap en erreur de l'appli, en gardant
// l'erreur d'origine dans la chaîne (errors.Is/As restent possibles).
func mapError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch code := zimbraConnector.FaultCode(err); code {
	case faultAuthFailed:
		return fmt.Errorf("%w: %w", ErrBadCredentials, err)
	case "":
		// Pas une faute SOAP : réseau, TLS, HTTP 404 sur une mauvaise URL…
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	default:
		return fmt.Errorf("erreur Carbonio %s: %w", code, err)
	}
}
