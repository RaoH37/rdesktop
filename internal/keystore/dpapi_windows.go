//go:build windows

package keystore

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// System renvoie le trousseau du système : ici DPAPI. Chaque secret est un
// fichier de dir/keystore, chiffré par Windows pour la session de
// l'utilisateur (illisible depuis un autre compte ou une autre machine).
func System(dir string) Store { return dpapi{dir: filepath.Join(dir, "keystore")} }

type dpapi struct{ dir string }

func (d dpapi) path(name string) string {
	return filepath.Join(d.dir, fileName(name)+".dpapi")
}

func (d dpapi) Get(name string) ([]byte, error) {
	raw, err := os.ReadFile(d.path(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return crypt(raw, false)
}

func (d dpapi) Set(name string, secret []byte) error {
	enc, err := crypt(secret, true)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d.dir, 0o700); err != nil {
		return err
	}
	tmp := d.path(name) + ".tmp"
	if err := os.WriteFile(tmp, enc, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, d.path(name))
}

func (d dpapi) Delete(name string) error {
	err := os.Remove(d.path(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// crypt : CryptProtectData (protect) ou CryptUnprotectData.
func crypt(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, ErrNotFound
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	const uiForbidden = 0x1 // CRYPTPROTECT_UI_FORBIDDEN
	var err error
	if protect {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, uiForbidden, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, uiForbidden, &out)
	}
	if err != nil {
		return nil, errors.Join(ErrUnavailable, err)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}
