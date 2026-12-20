//go:build !linux && !freebsd && !openbsd && !netbsd && !windows && !darwin

package keystore

// System : pas de trousseau connu sur ce système.
func System(dir string) Store { return unavailable{} }

type unavailable struct{}

func (unavailable) Get(string) ([]byte, error) { return nil, ErrUnavailable }
func (unavailable) Set(string, []byte) error   { return ErrUnavailable }
func (unavailable) Delete(string) error        { return nil }
