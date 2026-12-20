package vault

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"testing"
)

const testIter = 1000 // rapide ; la vraie valeur est DefaultIterations

func newTestVault(t *testing.T) (*Vault, Envelope) {
	t.Helper()
	v, env, err := Create("secret", testIter)
	if err != nil {
		t.Fatal(err)
	}
	return v, env
}

func TestUnlock(t *testing.T) {
	v, env := newTestVault(t)

	if _, err := Unlock("mauvais", env); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("Unlock(mauvais) err = %v, attendu ErrWrongPassword", err)
	}
	v2, err := Unlock("secret", env)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(v2.DatabaseKey(), v.DatabaseKey()) {
		t.Fatal("clé de la base différente après déverrouillage")
	}
}

func TestRewrapKeepsData(t *testing.T) {
	v, _ := newTestVault(t)

	env2, err := v.Wrap("nouveau", testIter)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Unlock("secret", env2); !errors.Is(err, ErrWrongPassword) {
		t.Fatal("l'ancien mot de passe ne doit plus fonctionner")
	}
	v2, err := Unlock("nouveau", env2)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(v2.DatabaseKey(), v.DatabaseKey()) {
		t.Fatal("clé de la base changée par le changement de mot de passe")
	}
}

func TestDatabaseKey(t *testing.T) {
	v, _ := newTestVault(t)
	other, _ := newTestVault(t)
	k := v.DatabaseKey()
	if len(k) != 32 || bytes.Equal(k, other.DatabaseKey()) || bytes.Equal(k, v.dek) {
		t.Fatal("clé de la base : longueur, unicité ou séparation d'avec la DEK")
	}
}

func TestWrappedKeyRejectsTampering(t *testing.T) {
	_, env := newTestVault(t)
	env.WrappedKey[len(env.WrappedKey)-1] ^= 1
	if _, err := Unlock("secret", env); !errors.Is(err, ErrWrongPassword) {
		t.Fatal("une DEK enveloppée modifiée doit être rejetée")
	}
}

func encrypt(t *testing.T, v *Vault, plain, aad []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := v.NewWriter(&buf, aad)
	if err != nil {
		t.Fatal(err)
	}
	// Écritures de tailles irrégulières pour éprouver le découpage en blocs.
	for rest := plain; len(rest) > 0; {
		n := min(len(rest), 7000)
		if _, err := w.Write(rest[:n]); err != nil {
			t.Fatal(err)
		}
		rest = rest[n:]
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decrypt(v *Vault, enc, aad []byte) ([]byte, error) {
	r, err := v.NewReader(bytes.NewReader(enc), aad)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

func TestStreamRoundTrip(t *testing.T) {
	v, _ := newTestVault(t)
	aad := []byte("eml:acc:42")
	for _, size := range []int{0, 1, chunkSize - 1, chunkSize, chunkSize + 1, 3*chunkSize + 123} {
		plain := make([]byte, size)
		rand.Read(plain)
		got, err := decrypt(v, encrypt(t, v, plain, aad), aad)
		if err != nil {
			t.Fatalf("taille %d : %v", size, err)
		}
		if !bytes.Equal(got, plain) {
			t.Fatalf("taille %d : contenu différent", size)
		}
	}
}

func TestStreamDetectsTamperingAndTruncation(t *testing.T) {
	v, _ := newTestVault(t)
	aad := []byte("eml:acc:42")
	plain := make([]byte, 2*chunkSize+10)
	rand.Read(plain)
	enc := encrypt(t, v, plain, aad)
	header := len(streamMagic) + streamSaltSize

	cases := map[string][]byte{
		"tronqué au bloc final": enc[:header+2*encChunkSize],
		"tronqué en milieu":     enc[:len(enc)-5],
		"vide après l'en-tête":  enc[:header],
		"octet modifié": func() []byte {
			c := bytes.Clone(enc)
			c[header+10] ^= 1
			return c
		}(),
	}
	for name, data := range cases {
		if _, err := decrypt(v, data, aad); !errors.Is(err, ErrCorrupted) {
			t.Errorf("%s : err = %v, attendu ErrCorrupted", name, err)
		}
	}
	if _, err := decrypt(v, enc, []byte("eml:acc:43")); !errors.Is(err, ErrCorrupted) {
		t.Error("aad différent : doit être rejeté")
	}
}

func TestDeviceWrap(t *testing.T) {
	v, _ := newTestVault(t)
	k := NewDeviceKey()
	wrapped, err := v.WrapForDevice(k, "acc1")
	if err != nil {
		t.Fatal(err)
	}
	v2, err := UnlockWithDevice(k, wrapped, "acc1")
	if err != nil || !bytes.Equal(v2.DatabaseKey(), v.DatabaseKey()) {
		t.Fatalf("déverrouillage : %v", err)
	}
	if _, err := UnlockWithDevice(NewDeviceKey(), wrapped, "acc1"); !errors.Is(err, ErrCorrupted) {
		t.Fatal("autre clé d'appareil acceptée")
	}
	if _, err := UnlockWithDevice(k, wrapped, "acc2"); !errors.Is(err, ErrCorrupted) {
		t.Fatal("autre compte accepté")
	}
}
