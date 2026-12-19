package applog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var errSentinel = errors.New("sentinelle alice@example.test")

type kindErr struct{ code string }

func (k *kindErr) Error() string   { return "faute pour bob@example.test" }
func (k *kindErr) LogKind() string { return "server:" + k.code }

func TestErrKind(t *testing.T) {
	RegisterKind(errSentinel, "sentinel")
	outer := errors.New("extérieure")
	RegisterKind(outer, "outer")
	cases := map[string]error{
		"":                          nil,
		"sentinel":                  fmt.Errorf("contexte carol@example.test: %w", errSentinel),
		"outer":                     fmt.Errorf("%w: %w", outer, errSentinel),
		"server:mail.NO_SUCH":       fmt.Errorf("x: %w", &kindErr{"mail.NO_SUCH"}),
		"timeout":                   fmt.Errorf("x: %w", context.DeadlineExceeded),
		"not_exist":                 &fs.PathError{Op: "open", Path: "/home/x", Err: fs.ErrNotExist},
		"other:*errors.errorString": fmt.Errorf("enveloppe: %w", errors.New("dave@example.test")),
	}
	for want, err := range cases {
		if got := ErrKind(err); got != want {
			t.Errorf("ErrKind(%v) = %q, attendu %q", err, got, want)
		}
	}
}

func TestErrAttrHidesText(t *testing.T) {
	var buf bytes.Buffer
	l := slog.New(slog.NewTextHandler(&buf, nil))
	l.Info("x", Err(fmt.Errorf("refus pour alice@example.test: %w", &kindErr{"service.PERM_DENIED"})))
	if strings.Contains(buf.String(), "@") || !strings.Contains(buf.String(), "err=server:service.PERM_DENIED") {
		t.Fatalf("journal = %q", buf.String())
	}
}

func TestRotation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	r, err := openRotating(path, 100)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Repeat("a", 39) + "\n" // 40 octets
	for range 3 {
		if _, err := r.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	r.Close()
	cur, _ := os.ReadFile(path)
	old, _ := os.ReadFile(path + ".1")
	if len(cur) != 40 || len(old) != 80 {
		t.Fatalf("courant = %d octets, précédent = %d", len(cur), len(old))
	}
	// Réouverture : on reprend à la taille existante, en ajout.
	r, _ = openRotating(path, 100)
	r.Write([]byte(line))
	r.Close()
	if cur, _ := os.ReadFile(path); len(cur) != 80 {
		t.Fatalf("courant = %d octets", len(cur))
	}
	if info, _ := os.Stat(path); info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Fatalf("droits = %v", info.Mode().Perm())
	}
}

func TestWithLevel(t *testing.T) {
	dir := t.TempDir()
	l, c, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	var lv slog.LevelVar
	acc := WithLevel(l, &lv).With("account", "a1")
	l.Debug("global debug")
	acc.Debug("compte debug 1")
	lv.Set(slog.LevelDebug)
	acc.Debug("compte debug 2")
	l.Info("global info")
	c.Close()
	out, _ := os.ReadFile(filepath.Join(dir, FileName))
	got := string(out)
	if strings.Contains(got, "global debug") || strings.Contains(got, "compte debug 1") ||
		!strings.Contains(got, "compte debug 2") || !strings.Contains(got, "account=a1") || !strings.Contains(got, "global info") {
		t.Fatalf("journal = %s", got)
	}
}

func TestTrace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "soap-debug.log")
	tr := NewTrace()
	l := tr.Logger()
	if l.Enabled(context.Background(), slog.LevelDebug) {
		t.Fatal("trace arrêtée mais active")
	}
	l.Debug("avant")
	if err := tr.Start(path); err != nil {
		t.Fatal(err)
	}
	l.Debug("pendant", "body", "{}")
	if err := tr.Stop(false); err != nil {
		t.Fatal(err)
	}
	l.Debug("après")
	out, _ := os.ReadFile(path)
	if got := string(out); strings.Contains(got, "avant") || !strings.Contains(got, "pendant") || strings.Contains(got, "après") {
		t.Fatalf("trace = %s", got)
	}
	tr.Start(path)
	if err := tr.Stop(true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("trace non effacée")
	}
}
