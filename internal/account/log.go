package account

import (
	"log/slog"

	"github.com/RaoH37/rdesktop/internal/applog"
	"github.com/RaoH37/rdesktop/internal/keystore"
	"github.com/RaoH37/rdesktop/internal/store"
)

func init() {
	applog.RegisterKind(ErrWrongPassword, "wrong_password")
	applog.RegisterKind(ErrPasswordChanged, "password_changed")
	applog.RegisterKind(ErrNeedsServer, "needs_server")
	applog.RegisterKind(ErrAlreadyExists, "already_exists")
	applog.RegisterKind(ErrInvalidInput, "invalid_input")
	applog.RegisterKind(ErrBodyUnavailable, "body_unavailable")
	applog.RegisterKind(ErrNoRecipient, "no_recipient")
	applog.RegisterKind(ErrBadAddress, "bad_address")
	applog.RegisterKind(ErrNotRemembered, "not_remembered")
	applog.RegisterKind(ErrNeedPassword, "need_password")
	applog.RegisterKind(keystore.ErrUnavailable, "keystore_unavailable")
	applog.RegisterKind(keystore.ErrNotFound, "keystore_not_found")
	applog.RegisterKind(store.ErrNotFound, "local_not_found")
	applog.RegisterKind(store.ErrWrongKey, "local_wrong_key")
	applog.RegisterKind(store.ErrDuplicate, "local_duplicate")
}

// log renvoie le journal du service (rien n'est écrit sans Service.Log).
func (s *Service) log() *slog.Logger { return applog.Or(s.Log) }

// log renvoie le journal de la session : ID local du compte (jamais
// l'email), niveau Debug en mode debug.
func (s *Session) log() *slog.Logger { return s.logger }
