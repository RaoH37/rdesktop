package account

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/RaoH37/rdesktop/internal/carbonio"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// Intervalle entre deux passes de synchronisation : préférence du compte
// (PrefSyncInterval, en minutes), modifiable pendant la synchronisation.
const (
	DefaultSyncInterval = 5 * time.Minute
	MinSyncInterval     = time.Minute
	MaxSyncInterval     = 24 * time.Hour
	PrefSyncInterval    = "sync_interval"
)

// SyncInterval renvoie l'intervalle de synchronisation du compte.
func (s *Session) SyncInterval() time.Duration {
	if d := time.Duration(s.syncEvery.Load()); d > 0 {
		return d
	}
	return DefaultSyncInterval
}

// SetSyncInterval enregistre l'intervalle de synchronisation (arrondi à la
// minute, entre MinSyncInterval et MaxSyncInterval). Il s'applique à
// l'attente en cours, sans lancer de passe.
func (s *Session) SetSyncInterval(ctx context.Context, d time.Duration) error {
	d = d.Round(time.Minute)
	if d < MinSyncInterval || d > MaxSyncInterval {
		return fmt.Errorf("%w : intervalle de synchronisation entre %d min et %d h",
			ErrInvalidInput, int(MinSyncInterval.Minutes()), int(MaxSyncInterval.Hours()))
	}
	if err := s.Mailbox.SetPref(ctx, PrefSyncInterval, strconv.Itoa(int(d.Minutes()))); err != nil {
		return err
	}
	s.syncEvery.Store(int64(d))
	s.log().Info("intervalle de synchronisation modifié", "minutes", int(d.Minutes()))
	s.mu.Lock()
	resched := s.syncResched
	s.mu.Unlock()
	if resched != nil {
		select {
		case resched <- struct{}{}:
		default: // un recalcul est déjà en attente
		}
	}
	return nil
}

// loadSyncInterval lit la préférence (valeur absente ou incorrecte : défaut).
func (s *Session) loadSyncInterval(ctx context.Context) {
	v, ok, err := s.Mailbox.GetPref(ctx, PrefSyncInterval)
	if err != nil || !ok {
		return
	}
	if n, err := strconv.Atoi(v); err == nil {
		if d := time.Duration(n) * time.Minute; d >= MinSyncInterval && d <= MaxSyncInterval {
			s.syncEvery.Store(int64(d))
		}
	}
}

// RemoteFactory crée l'accès à la boîte du serveur à partir d'un token
// (carbonio.Client.Mailbox en production, un faux serveur dans les tests).
// trace reçoit les échanges SOAP en mode debug (voir applog.Trace).
type RemoteFactory func(soapURL string, token carbonio.Token, trace *slog.Logger) appsync.Remote

// StartSync lance la synchronisation en tâche de fond, jusqu'à Close.
// onStatus, onChange et onFolder (dossier en cours, voir Engine.OnFolder ;
// peuvent être nil) sont appelés depuis la goroutine de synchronisation :
// l'UI doit repasser par fyne.Do.
// Sans RemoteFactory (Service.Remote nil), ne fait rien.
func (s *Session) StartSync(onStatus func(appsync.Status), onChange func(), onFolder func(folderID string)) {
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
		BodyDays: days, Connect: s.remote, OnChange: onChange, OnFolder: onFolder, Log: s.log(),
	}
	s.log().Info("synchronisation démarrée", "body_days", days, "interval_min", int(s.SyncInterval().Minutes()))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	wake, resched := make(chan struct{}, 1), make(chan struct{}, 1)
	s.syncCancel, s.syncDone, s.syncWake, s.syncResched, s.engine = cancel, done, wake, resched, engine
	go func() {
		defer close(done)
		engine.Loop(ctx, appsync.Schedule{Interval: s.SyncInterval, Wake: wake, Reschedule: resched}, onStatus)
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
	s.syncCancel, s.syncDone, s.syncWake, s.syncResched, s.engine = nil, nil, nil, nil, nil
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

// Tags lit les tags depuis la base locale.
func (s *Session) Tags(ctx context.Context) ([]appsync.Tag, error) {
	return appsync.LoadTags(ctx, s.Mailbox, s.Vault)
}

// PendingActions : nombre d'actions locales pas encore envoyées au serveur
// (perdues si le compte est supprimé).
func (s *Session) PendingActions(ctx context.Context) (int, error) {
	return s.Mailbox.CountPendingActions(ctx)
}

// Headers renvoie les en-têtes d'un dossier de la base locale, déchiffrés,
// triés selon le paramétrage du dossier (FolderSort ; par défaut, du plus
// récent au plus ancien).
func (s *Session) Headers(ctx context.Context, folderID string) ([]appsync.Header, error) {
	hs, err := appsync.LoadHeaders(ctx, s.Mailbox, s.Vault, folderID)
	if err != nil {
		return nil, err
	}
	f, err := s.FolderSort(ctx, folderID)
	if err != nil {
		return nil, err
	}
	SortHeaders(hs, f, s.Account.Email)
	return hs, nil
}

// TagHeaders lit depuis la base locale les en-têtes des messages qui portent
// le tag tagID (hors corbeille et spam).
func (s *Session) TagHeaders(ctx context.Context, tagID string) ([]appsync.Header, error) {
	return appsync.LoadTagHeaders(ctx, s.Mailbox, s.Vault, tagID)
}
