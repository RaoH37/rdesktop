package account

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/RaoH37/rdesktop/internal/carbonio"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// SyncInterval : délai entre deux passes de synchronisation.
const SyncInterval = 5 * time.Minute

// RemoteFactory crée l'accès à la boîte du serveur à partir d'un token
// (carbonio.Client.Mailbox en production, un faux serveur dans les tests).
// trace reçoit les échanges SOAP en mode debug (voir applog.Trace).
type RemoteFactory func(soapURL string, token carbonio.Token, trace *slog.Logger) appsync.Remote

// StartSync lance la synchronisation en tâche de fond, jusqu'à Close.
// onStatus et onChange (peuvent être nil) sont appelés depuis la goroutine
// de synchronisation : l'UI doit repasser par fyne.Do.
// Sans RemoteFactory (Service.Remote nil), ne fait rien.
func (s *Session) StartSync(onStatus func(appsync.Status), onChange func()) {
	if s.svc.Remote == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.syncCancel != nil {
		return
	}
	days := DefaultBodyDays
	if v, ok, err := s.Mailbox.GetPref(context.Background(), PrefBodyDays); err == nil && ok {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			days = n
		}
	}
	engine := &appsync.Engine{
		Mailbox: s.Mailbox, Vault: s.Vault, MailDir: s.Account.MailDir,
		BodyDays: days, Connect: s.remote, OnChange: onChange, Log: s.log(),
	}
	s.log().Info("synchronisation démarrée", "body_days", days)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	wake := make(chan struct{}, 1)
	s.syncCancel, s.syncDone, s.syncWake, s.engine = cancel, done, wake, engine
	go func() {
		defer close(done)
		engine.Loop(ctx, SyncInterval, wake, onStatus)
	}()
}

// SyncNow demande une passe de synchronisation immédiate.
func (s *Session) SyncNow() {
	s.mu.Lock()
	wake := s.syncWake
	s.mu.Unlock()
	if wake == nil {
		return
	}
	select {
	case wake <- struct{}{}:
	default: // une demande est déjà en attente
	}
}

// stopSync arrête la synchronisation et attend la fin de la passe en cours.
func (s *Session) stopSync() {
	s.mu.Lock()
	cancel, done := s.syncCancel, s.syncDone
	s.syncCancel, s.syncDone, s.syncWake, s.engine = nil, nil, nil, nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
		s.log().Info("synchronisation arrêtée")
	}
}

// remote est le appsync.Connector de la session : il réutilise le token
// tant qu'il est valable, et se reconnecte avec le mot de passe en mémoire
// sinon. Un mot de passe refusé n'est pas réessayé (pour ne pas bloquer le
// compte sur le serveur) avant UpdatePassword.
func (s *Session) remote(ctx context.Context, renew bool) (appsync.Remote, error) {
	s.mu.Lock()
	rejected, tok := s.passwordRejected, s.token
	s.mu.Unlock()
	if rejected {
		return nil, ErrPasswordChanged
	}
	if renew || tok.Raw == "" || time.Until(tok.ExpiresAt) < time.Minute {
		if err := s.Connect(ctx); err != nil {
			return nil, err
		}
		tok = s.Token()
	}
	return s.svc.Remote(s.Account.SOAPURL, tok, s.trace.Logger()), nil
}

// Folders renvoie les dossiers de la base locale, déchiffrés.
func (s *Session) Folders(ctx context.Context) ([]appsync.Folder, error) {
	return appsync.LoadFolders(ctx, s.Mailbox, s.Vault)
}

// PendingActions : nombre d'actions locales pas encore envoyées au serveur
// (perdues si le compte est supprimé).
func (s *Session) PendingActions(ctx context.Context) (int, error) {
	return s.Mailbox.CountPendingActions(ctx)
}

// Headers renvoie les en-têtes d'un dossier de la base locale, déchiffrés,
// du plus récent au plus ancien.
func (s *Session) Headers(ctx context.Context, folderID string) ([]appsync.Header, error) {
	return appsync.LoadHeaders(ctx, s.Mailbox, s.Vault, folderID)
}
