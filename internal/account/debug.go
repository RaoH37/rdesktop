package account

import (
	"context"
	"log/slog"
	"path/filepath"

	"github.com/RaoH37/rdesktop/internal/applog"
	"github.com/RaoH37/rdesktop/internal/store"
	"github.com/RaoH37/rdesktop/internal/vault"
)

// Mode debug d'un compte : préférence du compte (account.db), activée par
// l'utilisateur (par ex. à la demande de son administrateur), conservée
// d'un lancement à l'autre jusqu'à ce qu'il la désactive. Tant qu'il est
// actif :
//   - le journal de ce compte (rdesktop.log) passe au niveau Debug ;
//   - les échanges SOAP complets sont tracés dans TracePath. Ce fichier
//     contient des données personnelles en clair (adresses, objets,
//     extraits ; les secrets sont masqués par gosoap) : l'UI le dit avant
//     l'activation, et il est effacé à la désactivation.

// PrefDebug : préférence du mode debug ("1" actif).
const PrefDebug = "debug"

// TraceFileName : trace SOAP du compte, dans son dossier (accounts/<id>/).
const TraceFileName = "soap-debug.log"

// newSession prépare une session : journal propre au compte, trace SOAP, et
// mode debug rétabli s'il était actif.
func (s *Service) newSession(ctx context.Context, acc store.Account, v *vault.Vault, mb *store.Mailbox, password string) *Session {
	sess := &Session{Account: acc, Vault: v, Mailbox: mb, svc: s, password: password, trace: applog.NewTrace()}
	sess.level.Set(slog.LevelInfo)
	sess.logger = applog.WithLevel(s.log(), &sess.level).With("account", acc.ID)
	sess.loadSyncInterval(ctx)
	sess.loadDomainColor(ctx)
	sess.loadClickableLinks(ctx)
	if on, ok, err := mb.GetPref(ctx, PrefDirectDelete); err == nil && ok {
		sess.directDel.Store(on == "1")
	}
	if on, ok, err := mb.GetPref(ctx, PrefDebug); err == nil && ok && on == "1" {
		sess.applyDebug(true)
	}
	return sess
}

// Debug indique si le mode debug du compte est actif.
func (s *Session) Debug() bool { return s.trace.Active() }

// SetDebug active ou désactive le mode debug du compte. La désactivation
// efface la trace SOAP.
func (s *Session) SetDebug(ctx context.Context, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	if err := s.Mailbox.SetPref(ctx, PrefDebug, v); err != nil {
		return err
	}
	return s.applyDebug(on)
}

func (s *Session) applyDebug(on bool) error {
	if !on {
		s.log().Info("mode debug désactivé")
		s.level.Set(slog.LevelInfo)
		return s.trace.Stop(true)
	}
	s.level.Set(slog.LevelDebug)
	if err := s.trace.Start(s.TracePath()); err != nil {
		s.log().Error("trace SOAP impossible", applog.Err(err))
		return err
	}
	s.log().Info("mode debug actif", "trace", TraceFileName)
	return nil
}

// TracePath : fichier de la trace SOAP du compte.
func (s *Session) TracePath() string {
	return filepath.Join(s.svc.accountDir(s.Account.ID), TraceFileName)
}

// LogPath : journal de l'application (commun aux comptes).
func (s *Session) LogPath() string { return filepath.Join(s.svc.root, applog.FileName) }
