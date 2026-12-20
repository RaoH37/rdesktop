// Package account orchestre les comptes : création, déverrouillage hors
// ligne, connexion au serveur, changement de mot de passe, suppression.
//
// Il assemble store (bases), vault (chiffrement) et carbonio (serveur).
//
// Disposition sur disque :
//
//	<root>/app.db                      liste des comptes
//	<root>/accounts/<id>/account.db    base du compte
//	<mail_dir>                         .eml chiffrés ; par défaut
//	                                   <root>/accounts/<id>/mail, sinon
//	                                   <dossier choisi>/<id>
package account

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/RaoH37/rdesktop/internal/applog"
	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/keystore"
	"github.com/RaoH37/rdesktop/internal/store"
	"github.com/RaoH37/rdesktop/internal/vault"
)

// DefaultBodyDays : nombre de jours dont on télécharge le contenu des mails.
const DefaultBodyDays = 30

// PrefBodyDays : clé de préférence (account.db) du nombre de jours.
const PrefBodyDays = "body_days"

var (
	// ErrWrongPassword : le mot de passe ne déverrouille pas le compte local.
	ErrWrongPassword = vault.ErrWrongPassword
	// ErrPasswordChanged : le compte local s'ouvre, mais le serveur refuse ce
	// mot de passe. Il a probablement été changé côté serveur.
	ErrPasswordChanged = errors.New("le mot de passe a été changé sur le serveur")
	// ErrAlreadyExists : un compte avec cet email existe déjà.
	ErrAlreadyExists = errors.New("ce compte existe déjà")
	// ErrInvalidInput : champ invalide (le message précise lequel).
	ErrInvalidInput = errors.New("saisie invalide")
)

// Authenticator est la partie du client Carbonio utilisée ici
// (implémentée par *carbonio.Client, remplacée par un faux dans les tests).
type Authenticator interface {
	Login(ctx context.Context, soapURL, email, password string) (carbonio.Token, error)
}

// Service gère les comptes enregistrés dans un dossier racine.
type Service struct {
	root string
	app  *store.App
	auth Authenticator

	// KDFIterations : 0 = vault.DefaultIterations. Les tests le réduisent.
	KDFIterations int
	// Remote : accès à la boîte du serveur pour la synchronisation ;
	// nil = pas de synchronisation.
	Remote RemoteFactory
	// Log : journal (métadonnées seulement, voir internal/applog) ; nil = aucun.
	Log *slog.Logger
	// Keys : trousseau du système, pour « se souvenir de moi sur cet
	// ordinateur » (Session.Remember) ; nil = option indisponible.
	Keys keystore.Store
}

// Open ouvre (ou crée) app.db dans root.
func Open(root string, auth Authenticator) (*Service, error) {
	app, err := store.OpenApp(filepath.Join(root, "app.db"))
	if err != nil {
		return nil, err
	}
	return &Service{root: root, app: app, auth: auth}, nil
}

// Close ferme app.db.
func (s *Service) Close() error { return s.app.Close() }

// Root renvoie le dossier racine des données.
func (s *Service) Root() string { return s.root }

// List renvoie les comptes, le plus récemment utilisé en premier.
func (s *Service) List(ctx context.Context) ([]store.Account, error) {
	return s.app.ListAccounts(ctx)
}

// DefaultServer propose un serveur à partir du domaine de l'email.
func DefaultServer(email string) string {
	_, domain, ok := strings.Cut(strings.TrimSpace(email), "@")
	if !ok {
		return ""
	}
	return domain
}

// SOAPURLForServer construit l'URL SOAP à partir de ce que l'utilisateur a
// saisi comme serveur : un nom (« mail.exemple.fr », avec un port
// éventuel) ou une adresse complète dont seul le serveur est gardé (adresse
// du webmail, « …/service/soap »). Toujours en https : le mot de passe ne
// doit pas circuler en clair, même si « http:// » a été tapé.
func SOAPURLForServer(server string) (string, error) {
	s := strings.TrimSpace(server)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" ||
		u.User != nil || u.Hostname() == "" || strings.ContainsAny(u.Host, " \t") {
		return "", fmt.Errorf("%w : adresse du serveur incorrecte (ex. : mail.exemple.fr)", ErrInvalidInput)
	}
	return "https://" + strings.ToLower(u.Host) + "/service/soap", nil
}

// NewAccount regroupe la saisie du formulaire de création.
type NewAccount struct {
	Email    string
	Password string
	Server   string // nom du serveur saisi, voir SOAPURLForServer
	MailRoot string // "" = dossier par défaut
	BodyDays int    // 0 = DefaultBodyDays

	soapURL string // construite par validate
}

func (n *NewAccount) validate() error {
	n.Email = strings.TrimSpace(n.Email)
	addr, err := mail.ParseAddress(n.Email)
	if err != nil || addr.Address != n.Email {
		return fmt.Errorf("%w : adresse email incorrecte", ErrInvalidInput)
	}
	if n.Password == "" {
		return fmt.Errorf("%w : mot de passe vide", ErrInvalidInput)
	}
	if n.soapURL, err = SOAPURLForServer(n.Server); err != nil {
		return err
	}
	if n.BodyDays < 0 {
		return fmt.Errorf("%w : nombre de jours négatif", ErrInvalidInput)
	}
	if n.BodyDays == 0 {
		n.BodyDays = DefaultBodyDays
	}
	return nil
}

// Create vérifie les identifiants auprès du serveur (en ligne obligatoire),
// puis crée le compte local. En cas d'échec, rien n'est laissé sur le disque.
func (s *Service) Create(ctx context.Context, in NewAccount) (_ *Session, err error) {
	if err := in.validate(); err != nil {
		return nil, err
	}
	existing, err := s.app.ListAccounts(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range existing {
		if strings.EqualFold(a.Email, in.Email) {
			return nil, ErrAlreadyExists
		}
	}

	token, err := s.auth.Login(ctx, in.soapURL, in.Email, in.Password)
	if err != nil {
		s.log().Warn("création de compte : identifiants non vérifiés", applog.Err(err))
		return nil, err
	}

	v, env, err := vault.Create(in.Password, s.KDFIterations)
	if err != nil {
		return nil, err
	}

	id := newID()
	accDir := s.accountDir(id)
	mailDir := filepath.Join(accDir, "mail")
	if in.MailRoot != "" {
		mailDir = filepath.Join(in.MailRoot, id)
	}
	defer func() {
		if err != nil { // nettoyage en cas d'échec
			s.log().Error("création de compte annulée", applog.Err(err))
			os.RemoveAll(accDir)
			os.RemoveAll(mailDir)
		}
	}()
	if err := os.MkdirAll(mailDir, 0o700); err != nil {
		return nil, fmt.Errorf("création du dossier des mails: %w", err)
	}

	mb, err := store.OpenMailbox(filepath.Join(accDir, "account.db"), v.DatabaseKey())
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			mb.Close()
		}
	}()
	if err := mb.SetPref(ctx, PrefBodyDays, strconv.Itoa(in.BodyDays)); err != nil {
		return nil, err
	}

	now := time.Now()
	acc := store.Account{
		ID: id, Email: in.Email, SOAPURL: in.soapURL, MailDir: mailDir,
		KDFAlgo: env.KDF.Algo, KDFIter: env.KDF.Iterations, KDFSalt: env.KDF.Salt,
		WrappedKey: env.WrappedKey, CreatedAt: now, LastUsedAt: now,
	}
	if err := s.app.InsertAccount(ctx, acc); err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			return nil, ErrAlreadyExists
		}
		return nil, err
	}

	sess := s.newSession(ctx, acc, v, mb, in.Password)
	sess.setOnline(token)
	sess.log().Info("compte créé", "custom_mail_dir", in.MailRoot != "", "body_days", in.BodyDays)
	return sess, nil
}

// Unlock ouvre un compte localement, sans réseau. ErrWrongPassword si le mot
// de passe ne correspond pas. La session est hors ligne : appeler Connect.
func (s *Service) Unlock(ctx context.Context, id, password string) (*Session, error) {
	acc, err := s.app.GetAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	v, err := vault.Unlock(password, envelopeOf(acc))
	if err != nil {
		s.log().Info("déverrouillage refusé", "account", id, applog.Err(err))
		return nil, err
	}
	sess, err := s.openSession(ctx, acc, v, password)
	if err != nil {
		return nil, err
	}
	s.log().Info("compte déverrouillé", "account", id)
	return sess, nil
}

// openSession ouvre la base du compte déverrouillé (v) et prépare la session ;
// password : "" si le compte a été ouvert par le trousseau (UnlockRemembered).
func (s *Service) openSession(ctx context.Context, acc store.Account, v *vault.Vault, password string) (*Session, error) {
	id := acc.ID
	dbPath := filepath.Join(s.accountDir(id), "account.db")
	if store.IsPlaintextDB(dbPath) {
		// Base d'avant le chiffrement du fichier entier : recréée, la
		// synchronisation la remplit de nouveau (les .eml restent valides).
		s.log().Warn("ancienne base en clair : recréée", "account", id)
		if err := store.RemoveDB(dbPath); err != nil {
			return nil, err
		}
	}
	mb, err := store.OpenMailbox(dbPath, v.DatabaseKey())
	if err != nil {
		s.log().Error("ouverture de la base du compte", "account", id, applog.Err(err))
		return nil, err
	}
	now := time.Now()
	if err := s.app.TouchAccount(ctx, id, now); err != nil {
		mb.Close()
		return nil, err
	}
	acc.LastUsedAt = now
	return s.newSession(ctx, acc, v, mb, password), nil
}

// Rekey sert quand le mot de passe a été changé sur le serveur et que
// l'utilisateur a saisi le nouveau au lancement (le déverrouillage local a
// donc échoué). newPassword est d'abord vérifié en ligne, puis l'ancien
// déverrouille le compte, qui est re-protégé par le nouveau. Les données
// locales sont conservées.
func (s *Service) Rekey(ctx context.Context, id, oldPassword, newPassword string) (*Session, error) {
	acc, err := s.app.GetAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	token, err := s.auth.Login(ctx, acc.SOAPURL, acc.Email, newPassword)
	if err != nil {
		s.log().Warn("nouveau mot de passe refusé", "account", id, applog.Err(err))
		return nil, err
	}
	sess, err := s.Unlock(ctx, id, oldPassword)
	if err != nil {
		return nil, err
	}
	if err := sess.rewrap(ctx, newPassword); err != nil {
		sess.log().Error("re-protection du compte échouée", applog.Err(err))
		sess.Close()
		return nil, err
	}
	sess.setOnline(token)
	sess.log().Info("compte re-protégé par le nouveau mot de passe")
	return sess, nil
}

// Delete supprime un compte : enregistrement, base et mails locaux.
// Le compte sur le serveur n'est pas touché.
func (s *Service) Delete(ctx context.Context, id string) error {
	acc, err := s.app.GetAccount(ctx, id)
	if err != nil {
		return err
	}
	if err := s.app.DeleteAccount(ctx, id); err != nil {
		return err
	}
	if acc.DeviceKey != nil && s.Keys != nil {
		if err := s.Keys.Delete(deviceKeyName(id)); err != nil {
			s.log().Warn("clé d'appareil non effacée du trousseau", "account", id, applog.Err(err))
		}
	}
	// Garde-fou : on ne supprime que des dossiers créés par l'appli,
	// dont le nom est l'ID du compte.
	var errs []error
	for _, dir := range []string{acc.MailDir, s.accountDir(id)} {
		if filepath.Base(dir) == id || filepath.Base(filepath.Dir(dir)) == id {
			errs = append(errs, os.RemoveAll(dir))
		}
	}
	err = errors.Join(errs...)
	if err != nil {
		s.log().Error("compte supprimé, fichiers restants", "account", id, applog.Err(err))
	} else {
		s.log().Info("compte supprimé", "account", id)
	}
	return err
}

func (s *Service) accountDir(id string) string {
	return filepath.Join(s.root, "accounts", id)
}

func envelopeOf(a store.Account) vault.Envelope {
	return vault.Envelope{
		KDF:        vault.KDFParams{Algo: a.KDFAlgo, Iterations: a.KDFIter, Salt: a.KDFSalt},
		WrappedKey: a.WrappedKey,
	}
}

func newID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// AppPref lit une préférence globale de l'application (app.db, en clair :
// réglages d'affichage, rien de sensible) ; "" si elle n'est pas définie.
func (s *Service) AppPref(ctx context.Context, key string) (string, error) {
	v, _, err := s.app.GetPref(ctx, key)
	return v, err
}

// SetAppPref enregistre une préférence globale de l'application.
func (s *Service) SetAppPref(ctx context.Context, key, value string) error {
	return s.app.SetPref(ctx, key, value)
}
