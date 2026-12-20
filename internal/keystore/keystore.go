// Package keystore garde de petits secrets dans le trousseau du système :
// Secret Service (GNOME Keyring, KWallet…) par D-Bus sous Linux, DPAPI sous
// Windows (fichier chiffré pour la session de l'utilisateur), trousseau de
// macOS par la commande security.
//
// rdesktop n'y met qu'une clé d'appareil aléatoire par compte (« se souvenir
// de moi sur cet ordinateur »), jamais un mot de passe : voir
// account.Session.Remember.
package keystore

import "errors"

var (
	// ErrNotFound : aucun secret sous ce nom.
	ErrNotFound = errors.New("keystore: secret introuvable")
	// ErrUnavailable : pas de trousseau utilisable (service absent, refusé
	// par l'utilisateur…).
	ErrUnavailable = errors.New("keystore: trousseau du système indisponible")
)

// Store : trousseau. name identifie le secret (ex. "account:<id>").
type Store interface {
	Get(name string) ([]byte, error)
	Set(name string, secret []byte) error
	Delete(name string) error // aucune erreur si le secret n'existe pas
}

// Service : nom sous lequel rdesktop range ses secrets.
const Service = "rdesktop"

// Memory : trousseau en mémoire (tests).
type Memory struct{ m map[string][]byte }

func (s *Memory) Get(name string) ([]byte, error) {
	v, ok := s.m[name]
	if !ok {
		return nil, ErrNotFound
	}
	return append([]byte(nil), v...), nil
}

func (s *Memory) Set(name string, secret []byte) error {
	if s.m == nil {
		s.m = map[string][]byte{}
	}
	s.m[name] = append([]byte(nil), secret...)
	return nil
}

func (s *Memory) Delete(name string) error {
	delete(s.m, name)
	return nil
}
