// Package applog : journal de l'application (log/slog de la stdlib).
//
// Règle : le journal ne contient que des métadonnées techniques (étapes,
// durées, compteurs, ID locaux et ID d'éléments du serveur, codes de faute).
// Jamais de token, mot de passe, adresse, objet, contenu ni corps de requête.
// Le texte d'une erreur peut contenir ce genre de données (message d'une faute
// SOAP, chemin) : on ne journalise que sa catégorie, via Err.
//
// Fichiers, dans le dossier de config de l'appli :
//   - rdesktop.log (et rdesktop.log.1, la génération précédente) : journal tournant ;
//   - crash.log : sortie d'un plantage (pile d'appels), voir Open.
package applog

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	stdsync "sync"
)

const (
	// FileName : journal courant ; FileName+".1" : génération précédente.
	FileName = "rdesktop.log"
	// CrashFileName : pile d'appels des plantages.
	CrashFileName = "crash.log"
	// MaxSize : taille à partir de laquelle le journal change de génération.
	MaxSize = 5 << 20
	// LevelEnv : variable d'environnement du niveau ("debug" pour plus de détails).
	LevelEnv = "RDESKTOP_LOG"
)

// Discard renvoie un logger qui n'écrit rien (valeur par défaut des packages).
func Discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

// Or renvoie l (ou Discard s'il est nil).
func Or(l *slog.Logger) *slog.Logger {
	if l == nil {
		return Discard()
	}
	return l
}

// LevelFromEnv lit le niveau dans LevelEnv : Info par défaut.
func LevelFromEnv() slog.Level {
	if strings.EqualFold(os.Getenv(LevelEnv), "debug") {
		return slog.LevelDebug
	}
	return slog.LevelInfo
}

// Open ouvre le journal tournant de dir et redirige la sortie des plantages
// (panics, y compris dans les goroutines) vers crash.log. L'appelant ferme
// le io.Closer à la sortie.
func Open(dir string, level slog.Level) (*slog.Logger, io.Closer, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	w, err := openRotating(filepath.Join(dir, FileName), MaxSize)
	if err != nil {
		return nil, nil, err
	}
	closers := multiCloser{w}
	if crash, err := os.OpenFile(filepath.Join(dir, CrashFileName),
		os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600); err == nil {
		if err := debug.SetCrashOutput(crash, debug.CrashOptions{}); err == nil {
			closers = append(closers, crash)
		} else {
			crash.Close()
		}
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})), closers, nil
}

type multiCloser []io.Closer

func (m multiCloser) Close() error {
	var errs []error
	for _, c := range m {
		errs = append(errs, c.Close())
	}
	return errors.Join(errs...)
}

// rotating écrit dans un fichier, renommé en .1 quand il dépasse max.
type rotating struct {
	mu   stdsync.Mutex
	path string
	max  int64
	f    *os.File
	size int64
}

func openRotating(path string, max int64) (*rotating, error) {
	r := &rotating{path: path, max: max}
	if err := r.open(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *rotating) open() error {
	f, err := os.OpenFile(r.path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	r.f, r.size = f, st.Size()
	return nil
}

func (r *rotating) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return 0, os.ErrClosed
	}
	if r.size > 0 && r.size+int64(len(p)) > r.max {
		r.f.Close()
		os.Rename(r.path, r.path+".1") // remplace la génération précédente
		if err := r.open(); err != nil {
			r.f = nil
			return 0, err
		}
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

func (r *rotating) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}

// Kinder : une erreur qui donne elle-même sa catégorie (ex. faute SOAP :
// "server:<code>").
type Kinder interface{ LogKind() string }

var (
	kindsMu stdsync.RWMutex
	kinds   = map[error]string{}
)

// RegisterKind associe une catégorie à une erreur sentinelle. Chaque package
// enregistre les siennes (dans un init).
func RegisterKind(target error, kind string) {
	kindsMu.Lock()
	kinds[target] = kind
	kindsMu.Unlock()
}

// ErrKind renvoie la catégorie d'une erreur, sans son texte. La plus
// extérieure l'emporte (ex. « contenu indisponible » plutôt que « serveur
// injoignable » qu'elle enveloppe).
func ErrKind(err error) string {
	if err == nil {
		return ""
	}
	kindsMu.RLock()
	defer kindsMu.RUnlock()
	if k := findKind(err); k != "" {
		return k
	}
	return fmt.Sprintf("other:%T", innermost(err))
}

func findKind(err error) string {
	if err == nil {
		return ""
	}
	if k, ok := err.(Kinder); ok {
		return k.LogKind()
	}
	if k, ok := kinds[err]; ok {
		return k
	}
	switch err {
	case context.Canceled:
		return "canceled"
	case context.DeadlineExceeded:
		return "timeout"
	case fs.ErrNotExist:
		return "not_exist"
	case fs.ErrPermission:
		return "permission"
	}
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		return findKind(u.Unwrap())
	case interface{ Unwrap() []error }:
		for _, e := range u.Unwrap() {
			if k := findKind(e); k != "" {
				return k
			}
		}
	}
	return ""
}

func innermost(err error) error {
	for {
		switch u := err.(type) {
		case interface{ Unwrap() error }:
			if next := u.Unwrap(); next != nil {
				err = next
				continue
			}
		case interface{ Unwrap() []error }:
			if list := u.Unwrap(); len(list) > 0 && list[0] != nil {
				err = list[0]
				continue
			}
		}
		return err
	}
}

// Err : attribut "err" avec la catégorie de l'erreur (jamais son texte).
func Err(err error) slog.Attr { return slog.String("err", ErrKind(err)) }
