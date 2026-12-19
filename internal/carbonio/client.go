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
	"log/slog"
	"net/http"
	"time"

	"github.com/RaoH37/gosoap/v2/zimbraConnector"
	"github.com/RaoH37/gosoap/v2/zmailbox"

	"github.com/RaoH37/rdesktop/internal/applog"
)

var (
	// ErrBadCredentials : email ou mot de passe refusé par le serveur.
	ErrBadCredentials = errors.New("identifiants refusés par le serveur")
	// ErrUnreachable : serveur injoignable, ou URL SOAP incorrecte.
	ErrUnreachable = errors.New("serveur injoignable ou adresse du serveur incorrecte")
	// ErrNoToken : authentification sans token en retour. Cas attendu d'un
	// compte protégé par 2FA, pas encore géré.
	ErrNoToken = errors.New("le serveur n'a pas renvoyé de token (2FA activée ? non gérée pour l'instant)")
	// ErrServer : le serveur a répondu par une faute SOAP (voir FaultCode).
	ErrServer = errors.New("erreur Carbonio")
	// ErrAlreadyExists : un élément de ce nom existe déjà (mail.ALREADY_EXISTS).
	ErrAlreadyExists = errors.New("un dossier de ce nom existe déjà")
	// ErrInvalidName : nom refusé par le serveur (mail.INVALID_NAME).
	ErrInvalidName = errors.New("nom refusé par le serveur")
)

// ServerError est une faute SOAP renvoyée par le serveur.
// errors.Is(err, ErrServer) est vrai.
type ServerError struct {
	Code string // ex. "mail.NO_SUCH_FOLDER"
	Err  error  // erreur d'origine (peut être nil)
}

func (e *ServerError) Error() string {
	if e.Err == nil {
		return ErrServer.Error() + " " + e.Code
	}
	return ErrServer.Error() + " " + e.Code + ": " + e.Err.Error()
}

func (e *ServerError) Unwrap() []error { return []error{ErrServer, e.Err} }

// LogKind : catégorie pour le journal (le code seul, jamais le message de la
// faute, qui peut citer une adresse).
func (e *ServerError) LogKind() string { return "server:" + e.Code }

func init() {
	applog.RegisterKind(ErrBadCredentials, "bad_credentials")
	applog.RegisterKind(ErrUnreachable, "unreachable")
	applog.RegisterKind(ErrNoToken, "no_token")
	applog.RegisterKind(ErrServer, "server")
	applog.RegisterKind(ErrAuthExpired, "auth_expired")
	applog.RegisterKind(ErrNotFound, "not_found")
	applog.RegisterKind(ErrAlreadyExists, "already_exists")
	applog.RegisterKind(ErrInvalidName, "invalid_name")
}

// FaultCode renvoie le code de la faute SOAP contenue dans err, "" s'il n'y
// en a pas.
func FaultCode(err error) string {
	var se *ServerError
	if errors.As(err, &se) {
		return se.Code
	}
	return zimbraConnector.FaultCode(err)
}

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
		zmailbox.WithUserAgent("rdesktop"),
		zmailbox.WithTimeout(timeout),
	}
	if c.HTTP != nil {
		opts = append(opts, zmailbox.WithHTTPClient(c.HTTP))
	}
	opts = append(opts, traceOptions(traceFrom(ctx))...)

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

type traceKey struct{}

// WithTrace renvoie un contexte dont les connexions (Login) sont tracées dans
// trace (voir applog.Trace). Mailbox reçoit sa trace en paramètre.
func WithTrace(ctx context.Context, trace *slog.Logger) context.Context {
	if trace == nil {
		return ctx
	}
	return context.WithValue(ctx, traceKey{}, trace)
}

func traceFrom(ctx context.Context) *slog.Logger {
	l, _ := ctx.Value(traceKey{}).(*slog.Logger)
	return l
}

// traceOptions active le mode debug de gosoap vers trace. gosoap n'écrit et
// ne prépare rien tant que trace n'est pas actif (il teste Enabled) : la
// trace peut donc s'allumer et s'éteindre sans reconnexion. Les secrets sont
// masqués par gosoap, mais pas les adresses ni les contenus.
func traceOptions(trace *slog.Logger) []zmailbox.ZMailboxOption {
	if trace == nil {
		return nil
	}
	return []zmailbox.ZMailboxOption{zmailbox.WithDebugMode(), zmailbox.WithLogger(trace)}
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
		return &ServerError{Code: code, Err: err}
	}
}
