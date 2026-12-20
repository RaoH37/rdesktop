package account

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/RaoH37/rdesktop/internal/applog"
	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/keystore"
	"github.com/RaoH37/rdesktop/internal/vault"
)

// « Se souvenir de moi sur cet ordinateur » :
//
//   - une clé d'appareil aléatoire va dans le trousseau du système
//     (Service.Keys) ; la DEK, enveloppée par cette clé, va dans app.db
//     (accounts.device_key). Le mot de passe n'est stocké nulle part.
//   - UnlockRemembered ouvre alors le compte sans mot de passe ;
//   - le jeton Carbonio est gardé dans la base du compte (chiffrée) pour se
//     reconnecter ; expiré ou refusé, la synchronisation renvoie
//     ErrNeedPassword et l'UI demande le mot de passe (UpdatePassword).
//
// Forget efface les trois.

var (
	// ErrNotRemembered : le compte ne se souvient pas de cet ordinateur (ou sa
	// clé a disparu du trousseau) : il faut le mot de passe.
	ErrNotRemembered = errors.New("compte non mémorisé sur cet ordinateur")
	// ErrNeedPassword : compte ouvert sans mot de passe (trousseau) et jeton
	// Carbonio expiré ou refusé : le mot de passe est nécessaire pour se
	// reconnecter.
	ErrNeedPassword = errors.New("mot de passe nécessaire pour se reconnecter")
)

// tokenSecret : nom du jeton Carbonio dans la table secrets du compte.
const tokenSecret = "carbonio_token"

func deviceKeyName(accountID string) string { return "account:" + accountID }

// RememberAvailable : un trousseau est configuré (il peut encore échouer à
// l'usage : service absent, refusé…).
func (s *Service) RememberAvailable() bool { return s.Keys != nil }

// Remembered indique si le compte se souvient de cet ordinateur.
func (s *Session) Remembered() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Account.DeviceKey != nil
}

// Remember : le compte s'ouvrira sans mot de passe sur cet ordinateur.
func (s *Session) Remember(ctx context.Context) error {
	keys := s.svc.Keys
	if keys == nil {
		return keystore.ErrUnavailable
	}
	id := s.Account.ID
	k := vault.NewDeviceKey()
	wrapped, err := s.Vault.WrapForDevice(k, id)
	if err != nil {
		return err
	}
	if err := keys.Set(deviceKeyName(id), k); err != nil {
		s.log().Warn("trousseau : clé d'appareil non enregistrée", applog.Err(err))
		return err
	}
	if err := s.svc.app.SetDeviceKey(ctx, id, wrapped); err != nil {
		keys.Delete(deviceKeyName(id))
		return err
	}
	s.mu.Lock()
	s.Account.DeviceKey = wrapped
	tok := s.token
	s.mu.Unlock()
	s.saveToken(tok)
	s.log().Info("compte mémorisé sur cet ordinateur")
	return nil
}

// Forget : le mot de passe sera de nouveau demandé à chaque ouverture.
func (s *Session) Forget(ctx context.Context) error {
	id := s.Account.ID
	if err := s.svc.app.SetDeviceKey(ctx, id, nil); err != nil {
		return err
	}
	s.mu.Lock()
	s.Account.DeviceKey = nil
	s.mu.Unlock()
	if err := s.Mailbox.DeleteSecret(ctx, tokenSecret); err != nil {
		return err
	}
	if s.svc.Keys != nil {
		// La DEK enveloppée est déjà effacée : une clé restée dans le
		// trousseau n'ouvre plus rien.
		if err := s.svc.Keys.Delete(deviceKeyName(id)); err != nil {
			s.log().Warn("trousseau : clé d'appareil non effacée", applog.Err(err))
		}
	}
	s.log().Info("compte oublié sur cet ordinateur")
	return nil
}

// UnlockRemembered ouvre un compte mémorisé, sans mot de passe ni réseau.
// ErrNotRemembered si le compte n'est pas mémorisé ou si sa clé n'est plus
// dans le trousseau ; keystore.ErrUnavailable si le trousseau ne répond pas.
func (s *Service) UnlockRemembered(ctx context.Context, id string) (*Session, error) {
	acc, err := s.app.GetAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	if acc.DeviceKey == nil || s.Keys == nil {
		return nil, ErrNotRemembered
	}
	k, err := s.Keys.Get(deviceKeyName(id))
	if errors.Is(err, keystore.ErrNotFound) {
		s.log().Info("clé d'appareil absente du trousseau", "account", id)
		return nil, ErrNotRemembered
	}
	if err != nil {
		s.log().Warn("trousseau illisible", "account", id, applog.Err(err))
		return nil, err
	}
	v, err := vault.UnlockWithDevice(k, acc.DeviceKey, id)
	if err != nil {
		s.log().Warn("clé d'appareil refusée", "account", id, applog.Err(err))
		return nil, ErrNotRemembered
	}
	sess, err := s.openSession(ctx, acc, v, "")
	if err != nil {
		return nil, err
	}
	sess.loadToken(ctx)
	s.log().Info("compte déverrouillé par le trousseau", "account", id)
	return sess, nil
}

// storedToken : forme du jeton dans la table secrets.
type storedToken struct {
	Raw     string `json:"raw"`
	Expires int64  `json:"expires"` // secondes ; 0 : inconnue
}

// saveToken garde le jeton dans la base du compte, si le compte est mémorisé.
func (s *Session) saveToken(t carbonio.Token) {
	if !s.Remembered() || t.Raw == "" {
		return
	}
	st := storedToken{Raw: t.Raw}
	if !t.ExpiresAt.IsZero() {
		st.Expires = t.ExpiresAt.Unix()
	}
	raw, err := json.Marshal(st)
	if err == nil {
		err = s.Mailbox.SetSecret(context.Background(), tokenSecret, string(raw))
	}
	if err != nil {
		s.log().Warn("jeton non conservé", applog.Err(err))
	}
}

// loadToken reprend le jeton conservé, s'il n'a pas expiré.
func (s *Session) loadToken(ctx context.Context) {
	raw, ok, err := s.Mailbox.GetSecret(ctx, tokenSecret)
	if err != nil || !ok {
		return
	}
	var st storedToken
	if err := json.Unmarshal([]byte(raw), &st); err != nil || st.Raw == "" {
		return
	}
	t := carbonio.Token{Raw: st.Raw}
	if st.Expires > 0 {
		t.ExpiresAt = time.Unix(st.Expires, 0)
		if time.Until(t.ExpiresAt) < time.Minute {
			s.log().Info("jeton conservé expiré")
			return
		}
	}
	s.mu.Lock()
	s.token = t
	s.mu.Unlock()
	s.log().Info("jeton conservé repris", "token_minutes", int(time.Until(t.ExpiresAt).Minutes()))
}
