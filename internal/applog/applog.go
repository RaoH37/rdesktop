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
//
// Mode debug d'un compte (préférence du compte, voir account.Session.SetDebug) :
// le journal de ce compte passe au niveau Debug (WithLevel), et les échanges
// SOAP complets sont tracés dans un fichier à part (Trace). Cette trace,
// elle, contient des données personnelles : elle n'existe que sur demande
// explicite de l'utilisateur et est effacée quand il désactive le mode.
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
	stdsync "sync"
)

const (
	// FileName : journal courant ; FileName+".1" : génération précédente.
	FileName = "rdesktop.log"
	// CrashFileName : pile d'appels des plantages.
	CrashFileName = "crash.log"
	// MaxSize : taille à partir de laquelle le journal change de génération.
	MaxSize = 5 << 20
	// TraceMaxSize : idem pour la trace SOAP.
	TraceMaxSize = 20 << 20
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

// Open ouvre le journal tournant de dir (niveau Info, voir WithLevel) et
// redirige la sortie des plantages (panics, y compris dans les goroutines)
// vers crash.log. L'appelant ferme le io.Closer à la sortie.
func Open(dir string) (*slog.Logger, io.Closer, error) {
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
	base := slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug})
	return slog.New(&levelHandler{base: base, level: slog.LevelInfo}), closers, nil
}

// levelHandler filtre un handler qui accepte tout (base) selon un niveau
// propre : chaque compte peut avoir le sien sur le même fichier.
type levelHandler struct {
	base  slog.Handler
	level slog.Leveler
}

func (h *levelHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= h.level.Level() && h.base.Enabled(ctx, l)
}

func (h *levelHandler) Handle(ctx context.Context, r slog.Record) error { return h.base.Handle(ctx, r) }

func (h *levelHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &levelHandler{base: h.base.WithAttrs(attrs), level: h.level}
}

func (h *levelHandler) WithGroup(name string) slog.Handler {
	return &levelHandler{base: h.base.WithGroup(name), level: h.level}
}

// WithLevel renvoie l avec le niveau level (un *slog.LevelVar permet de le
// changer à chaud). Sans effet sur un logger qui ne vient pas de Open.
func WithLevel(l *slog.Logger, level slog.Leveler) *slog.Logger {
	if h, ok := l.Handler().(*levelHandler); ok {
		return slog.New(&levelHandler{base: h.base, level: level})
	}
	return l
}

// Trace est la trace SOAP d'un compte en mode debug. Son logger (Logger) est
// donné une fois pour toutes à gosoap (WithDebugMode + WithLogger) : il
// n'écrit rien tant que Start n'a pas été appelé, et gosoap ne prépare
// alors aucune trace (il teste Enabled). Activer ou couper la trace ne
// demande donc pas de reconnexion.
type Trace struct {
	mu     stdsync.Mutex
	w      *rotating // nil : trace arrêtée
	logger *slog.Logger
}

// NewTrace renvoie une trace arrêtée.
func NewTrace() *Trace {
	t := &Trace{}
	t.logger = slog.New(&traceHandler{t: t, h: slog.NewTextHandler(t, &slog.HandlerOptions{Level: slog.LevelDebug})})
	return t
}

// Logger renvoie le logger à donner à gosoap.
func (t *Trace) Logger() *slog.Logger { return t.logger }

// Active indique si la trace écrit.
func (t *Trace) Active() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.w != nil
}

// Start écrit la trace dans path (ajout ; path+".1" pour la génération précédente).
func (t *Trace) Start(path string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.w != nil {
		return nil
	}
	w, err := openRotating(path, TraceMaxSize)
	if err != nil {
		return err
	}
	t.w = w
	return nil
}

// Stop arrête la trace ; remove efface aussi ses fichiers.
func (t *Trace) Stop(remove bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.w == nil {
		return nil
	}
	err := t.w.Close()
	if remove {
		for _, p := range []string{t.w.path, t.w.path + ".1"} {
			if rerr := os.Remove(p); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
				err = errors.Join(err, rerr)
			}
		}
	}
	t.w = nil
	return err
}

// Write : sortie du handler texte de la trace.
func (t *Trace) Write(p []byte) (int, error) {
	t.mu.Lock()
	w := t.w
	t.mu.Unlock()
	if w == nil {
		return len(p), nil // arrêtée entre Enabled et Write : on jette
	}
	return w.Write(p)
}

type traceHandler struct {
	t *Trace
	h slog.Handler
}

func (h *traceHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.t.Active() && h.h.Enabled(ctx, l)
}
func (h *traceHandler) Handle(ctx context.Context, r slog.Record) error { return h.h.Handle(ctx, r) }
func (h *traceHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &traceHandler{t: h.t, h: h.h.WithAttrs(attrs)}
}
func (h *traceHandler) WithGroup(name string) slog.Handler {
	return &traceHandler{t: h.t, h: h.h.WithGroup(name)}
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
