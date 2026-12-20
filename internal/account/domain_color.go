package account

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// PrefDomainColor : préférence du compte (account.db), couleur des badges
// d'adresse du même domaine que le compte : "1"…"9" (palette des dossiers),
// "#rrggbb", ou "" (aucune). Locale, jamais envoyée au serveur.
const PrefDomainColor = "domain_color"

// DefaultDomainColor : bleu de la palette.
const DefaultDomainColor = "1"

// DomainColor renvoie la couleur des badges du domaine du compte.
func (s *Session) DomainColor() string {
	if c, ok := s.domainColor.Load().(string); ok {
		return c
	}
	return DefaultDomainColor
}

// SetDomainColor enregistre la couleur des badges du domaine du compte.
func (s *Session) SetDomainColor(ctx context.Context, c string) error {
	if !validDomainColor(c) {
		return fmt.Errorf("%w : couleur %q", ErrInvalidInput, c)
	}
	if err := s.Mailbox.SetPref(ctx, PrefDomainColor, c); err != nil {
		return err
	}
	s.domainColor.Store(c)
	s.log().Info("couleur du domaine modifiée")
	return nil
}

func (s *Session) loadDomainColor(ctx context.Context) {
	if c, ok, err := s.Mailbox.GetPref(ctx, PrefDomainColor); err == nil && ok && validDomainColor(c) {
		s.domainColor.Store(c)
	}
}

// validDomainColor : "", "1"…"9" ou "#rrggbb".
func validDomainColor(c string) bool {
	if c == "" {
		return true
	}
	if hex, ok := strings.CutPrefix(c, "#"); ok {
		_, err := strconv.ParseUint(hex, 16, 32)
		return len(hex) == 6 && err == nil
	}
	n, err := strconv.Atoi(c)
	return err == nil && n >= 1 && n <= 9 && len(c) == 1
}

// Domain renvoie le domaine de l'adresse du compte, en minuscules.
func (s *Session) Domain() string { return EmailDomain(s.Account.Email) }

// EmailDomain : partie après le dernier « @ », en minuscules ; "" sans « @ ».
func EmailDomain(email string) string {
	i := strings.LastIndexByte(email, '@')
	if i < 0 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(email[i+1:]))
}
