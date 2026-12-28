package account

import "context"

// PrefClickableLinks : préférence locale du compte (account.db, jamais
// envoyée au serveur) ; "1" : liens http(s) cliquables dans le lecteur
// (texte sélectionnable sur demande). Absente ou "0" : texte sélectionnable,
// sans liens (défaut).
const PrefClickableLinks = "clickable_links"

// ClickableLinks indique si le lecteur rend les liens cliquables.
func (s *Session) ClickableLinks() bool { return s.links.Load() }

// SetClickableLinks enregistre la préférence des liens cliquables.
func (s *Session) SetClickableLinks(ctx context.Context, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	if err := s.Mailbox.SetPref(ctx, PrefClickableLinks, v); err != nil {
		return err
	}
	s.links.Store(on)
	s.log().Info("liens cliquables modifiés", "on", on)
	return nil
}

func (s *Session) loadClickableLinks(ctx context.Context) {
	if on, ok, err := s.Mailbox.GetPref(ctx, PrefClickableLinks); err == nil && ok {
		s.links.Store(on == "1")
	}
}
