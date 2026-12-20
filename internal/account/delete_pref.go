package account

import "context"

// PrefDirectDelete : préférence du compte (account.db) ; "1" : « Supprimer »
// supprime définitivement les messages au lieu de les mettre à la corbeille
// (défaut). Dans la corbeille, la suppression est toujours définitive.
const PrefDirectDelete = "direct_delete"

// DirectDelete indique si « Supprimer » supprime définitivement les messages.
func (s *Session) DirectDelete() bool { return s.directDel.Load() }

// SetDirectDelete enregistre le comportement de « Supprimer ».
func (s *Session) SetDirectDelete(ctx context.Context, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	if err := s.Mailbox.SetPref(ctx, PrefDirectDelete, v); err != nil {
		return err
	}
	s.directDel.Store(on)
	s.log().Info("suppression des messages modifiée", "direct", on)
	return nil
}
