package account

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RaoH37/rdesktop/internal/applog"
	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/store"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
	"github.com/RaoH37/rdesktop/internal/vault"
)

// Session est un compte déverrouillé. Le mot de passe reste en mémoire le
// temps de la session pour se reconnecter quand le token expire ; il n'est
// jamais écrit sur le disque.
type Session struct {
	Account store.Account
	Vault   *vault.Vault
	Mailbox *store.Mailbox

	svc      *Service
	mu       sync.Mutex
	password string
	token    carbonio.Token
	online   bool
	// passwordRejected : le serveur a refusé le mot de passe ; on ne le
	// réessaie plus avant UpdatePassword.
	passwordRejected bool

	logger *slog.Logger  // journal du compte (voir newSession)
	level  slog.LevelVar // Debug en mode debug
	trace  *applog.Trace // trace SOAP, active en mode debug

	syncCancel  context.CancelFunc
	syncDone    chan struct{}
	syncWake    chan struct{}
	syncResched chan struct{}   // SetSyncInterval → Loop
	syncEvery   atomic.Int64    // intervalle (time.Duration) ; 0 : défaut
	directDel   atomic.Bool     // préférence PrefDirectDelete
	links       atomic.Bool     // préférence PrefClickableLinks
	domainColor atomic.Value    // string, préférence PrefDomainColor (absente : défaut)
	engine      *appsync.Engine // nil sans synchronisation
}

// Online indique si la dernière connexion au serveur a réussi.
func (s *Session) Online() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.online
}

// Token renvoie le token courant (vide si hors ligne).
func (s *Session) Token() carbonio.Token {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token
}

// Connect s'authentifie auprès du serveur avec le mot de passe de la session.
// Erreurs :
//   - carbonio.ErrUnreachable : hors ligne, la session reste utilisable ;
//   - ErrPasswordChanged : le serveur refuse le mot de passe qui a pourtant
//     ouvert le compte local, voir UpdatePassword.
//   - ErrNeedPassword : compte ouvert par le trousseau, sans mot de passe en
//     mémoire (aucune requête n'est faite), voir UpdatePassword.
func (s *Session) Connect(ctx context.Context) error {
	s.mu.Lock()
	pw := s.password
	s.mu.Unlock()
	if pw == "" {
		s.setOffline()
		return ErrNeedPassword
	}

	token, err := s.svc.auth.Login(carbonio.WithTrace(ctx, s.trace.Logger()), s.Account.SOAPURL, s.Account.Email, pw)
	if err != nil {
		s.log().Warn("connexion échouée", applog.Err(err))
		s.setOffline()
		if errors.Is(err, carbonio.ErrBadCredentials) {
			s.mu.Lock()
			s.passwordRejected = true
			s.mu.Unlock()
			return ErrPasswordChanged
		}
		return err
	}
	s.setOnline(token)
	s.log().Info("connecté", "token_minutes", int(time.Until(token.ExpiresAt).Minutes()))
	return nil
}

// UpdatePassword : le mot de passe a changé sur le serveur pendant que le
// compte est ouvert, ou il manque (compte ouvert par le trousseau, jeton
// expiré : ErrNeedPassword). Il est vérifié en ligne, puis protège le compte
// local et reste en mémoire pour se reconnecter.
func (s *Session) UpdatePassword(ctx context.Context, newPassword string) error {
	token, err := s.svc.auth.Login(carbonio.WithTrace(ctx, s.trace.Logger()), s.Account.SOAPURL, s.Account.Email, newPassword)
	if err != nil {
		s.log().Warn("nouveau mot de passe refusé", applog.Err(err))
		return err
	}
	if err := s.rewrap(ctx, newPassword); err != nil {
		s.log().Error("re-protection du compte échouée", applog.Err(err))
		return err
	}
	s.setOnline(token)
	s.log().Info("compte re-protégé par le nouveau mot de passe")
	return nil
}

// Close arrête la synchronisation, ferme la base du compte et oublie les
// secrets en mémoire.
func (s *Session) Close() error {
	s.stopSync()
	s.trace.Stop(false) // conservée : le mode debug reste actif au prochain lancement
	s.mu.Lock()
	s.password, s.token, s.online = "", carbonio.Token{}, false
	s.mu.Unlock()
	return s.Mailbox.Close()
}

func (s *Session) rewrap(ctx context.Context, newPassword string) error {
	env, err := s.Vault.Wrap(newPassword, s.svc.KDFIterations)
	if err != nil {
		return err
	}
	if err := s.svc.app.UpdateAccountKey(ctx, s.Account.ID,
		env.KDF.Algo, env.KDF.Iterations, env.KDF.Salt, env.WrappedKey); err != nil {
		return err
	}
	s.mu.Lock()
	s.password = newPassword
	s.Account.KDFAlgo, s.Account.KDFIter, s.Account.KDFSalt, s.Account.WrappedKey =
		env.KDF.Algo, env.KDF.Iterations, env.KDF.Salt, env.WrappedKey
	s.mu.Unlock()
	return nil
}

func (s *Session) setOnline(t carbonio.Token) {
	s.mu.Lock()
	s.token, s.online, s.passwordRejected = t, true, false
	s.mu.Unlock()
	s.saveToken(t)
}

func (s *Session) setOffline() {
	s.mu.Lock()
	s.token, s.online = carbonio.Token{}, false
	s.mu.Unlock()
}
