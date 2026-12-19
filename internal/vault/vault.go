// Package vault chiffre les données locales d'un compte.
//
// Hiérarchie des clés :
//
//	mot de passe ──PBKDF2-SHA256──► KEK (jamais stockée)
//	                                  │ AES-256-GCM
//	                                  ▼
//	DEK aléatoire 256 bits, stockée chiffrée (« enveloppée ») dans app.db
//	  ├─► Seal/Open : petites valeurs (métadonnées, tokens) en base
//	  └─► NewWriter/NewReader : fichiers (.eml), une sous-clé HKDF par fichier
//
// Le mot de passe n'est jamais stocké : déchiffrer la DEK suffit à le
// vérifier, ce qui permet d'ouvrir un compte hors ligne.
//
// Uniquement la bibliothèque standard (crypto/pbkdf2, crypto/hkdf, crypto/aes).
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
)

const (
	keySize  = 32 // AES-256
	saltSize = 16

	// DefaultIterations suit la recommandation OWASP pour PBKDF2-SHA256.
	DefaultIterations = 600_000

	// KDFPBKDF2SHA256 identifie l'algorithme de dérivation (stocké en base
	// pour pouvoir en changer plus tard).
	KDFPBKDF2SHA256 = "pbkdf2-sha256"

	sealVersion = 1
)

var (
	// ErrWrongPassword : le mot de passe ne déchiffre pas la DEK.
	ErrWrongPassword = errors.New("vault: mot de passe incorrect")
	// ErrCorrupted : données modifiées, tronquées ou chiffrées avec une autre clé.
	ErrCorrupted = errors.New("vault: données corrompues ou clé incorrecte")
)

// KDFParams décrit la dérivation de la KEK. Stocké en clair avec le compte.
type KDFParams struct {
	Algo       string
	Iterations int
	Salt       []byte
}

// Envelope est ce qu'on stocke pour un compte : les paramètres KDF et la DEK
// chiffrée par la KEK.
type Envelope struct {
	KDF        KDFParams
	WrappedKey []byte
}

// Vault détient la DEK déverrouillée d'un compte. À garder uniquement en mémoire.
type Vault struct {
	dek  []byte
	aead cipher.AEAD
}

// Create génère une nouvelle DEK protégée par password.
// iterations <= 0 utilise DefaultIterations (les tests passent une petite valeur).
func Create(password string, iterations int) (*Vault, Envelope, error) {
	dek := make([]byte, keySize)
	rand.Read(dek) // ne renvoie jamais d'erreur (Go ≥ 1.24)

	v, err := newVault(dek)
	if err != nil {
		return nil, Envelope{}, err
	}
	env, err := v.Wrap(password, iterations)
	if err != nil {
		return nil, Envelope{}, err
	}
	return v, env, nil
}

// Unlock déchiffre la DEK avec password. Renvoie ErrWrongPassword si le mot
// de passe est faux.
func Unlock(password string, env Envelope) (*Vault, error) {
	kek, err := deriveKEK(password, env.KDF)
	if err != nil {
		return nil, err
	}
	dek, err := open(kek, env.WrappedKey, []byte("rdesktop/dek"))
	if err != nil {
		return nil, ErrWrongPassword
	}
	return newVault(dek)
}

// Wrap chiffre la DEK avec un (nouveau) mot de passe, avec un nouveau sel.
// Sert à la création et au changement de mot de passe : les données déjà
// chiffrées par la DEK restent valides.
func (v *Vault) Wrap(password string, iterations int) (Envelope, error) {
	if iterations <= 0 {
		iterations = DefaultIterations
	}
	params := KDFParams{Algo: KDFPBKDF2SHA256, Iterations: iterations, Salt: make([]byte, saltSize)}
	rand.Read(params.Salt)

	kek, err := deriveKEK(password, params)
	if err != nil {
		return Envelope{}, err
	}
	wrapped, err := seal(kek, v.dek, []byte("rdesktop/dek"))
	if err != nil {
		return Envelope{}, err
	}
	return Envelope{KDF: params, WrappedKey: wrapped}, nil
}

// Seal chiffre une petite valeur. aad (« additional authenticated data »)
// lie le chiffré à son contexte, par ex. "message:1234:subject" : un chiffré
// copié vers une autre ligne ou colonne ne se déchiffrera pas.
func (v *Vault) Seal(plaintext, aad []byte) []byte {
	nonce := make([]byte, v.aead.NonceSize())
	rand.Read(nonce)
	out := append([]byte{sealVersion}, nonce...)
	return v.aead.Seal(out, nonce, plaintext, aad)
}

// Open déchiffre une valeur produite par Seal avec le même aad.
func (v *Vault) Open(ciphertext, aad []byte) ([]byte, error) {
	ns := v.aead.NonceSize()
	if len(ciphertext) < 1+ns+v.aead.Overhead() || ciphertext[0] != sealVersion {
		return nil, ErrCorrupted
	}
	pt, err := v.aead.Open(nil, ciphertext[1:1+ns], ciphertext[1+ns:], aad)
	if err != nil {
		return nil, ErrCorrupted
	}
	return pt, nil
}

// SealString et OpenString : variantes pratiques pour du texte.
func (v *Vault) SealString(s, aad string) []byte { return v.Seal([]byte(s), []byte(aad)) }

func (v *Vault) OpenString(ciphertext []byte, aad string) (string, error) {
	pt, err := v.Open(ciphertext, []byte(aad))
	return string(pt), err
}

func newVault(dek []byte) (*Vault, error) {
	aead, err := newGCM(dek)
	if err != nil {
		return nil, err
	}
	return &Vault{dek: dek, aead: aead}, nil
}

func deriveKEK(password string, p KDFParams) ([]byte, error) {
	if p.Algo != KDFPBKDF2SHA256 {
		return nil, fmt.Errorf("vault: algorithme KDF inconnu %q", p.Algo)
	}
	return pbkdf2.Key(sha256.New, password, p.Salt, p.Iterations, keySize)
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// seal/open à clé ponctuelle (pour envelopper la DEK).
func seal(key, plaintext, aad []byte) ([]byte, error) {
	v, err := newVault(key)
	if err != nil {
		return nil, err
	}
	return v.Seal(plaintext, aad), nil
}

func open(key, ciphertext, aad []byte) ([]byte, error) {
	v, err := newVault(key)
	if err != nil {
		return nil, err
	}
	return v.Open(ciphertext, aad)
}
