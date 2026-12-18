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
	ct := v.SealString("bonjour", "ctx")

	if _, err := Unlock("mauvais", env); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("Unlock(mauvais) err = %v, attendu ErrWrongPassword", err)
	}
	v2, err := Unlock("secret", env)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := v2.OpenString(ct, "ctx"); err != nil || got != "bonjour" {
		t.Fatalf("OpenString = %q, %v", got, err)
	}
}

func TestRewrapKeepsData(t *testing.T) {
	v, _ := newTestVault(t)
	ct := v.SealString("donnée", "ctx")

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
	if got, _ := v2.OpenString(ct, "ctx"); got != "donnée" {
		t.Fatalf("données perdues après changement de mot de passe : %q", got)
	}
}

func TestSealRejectsWrongContextAndTampering(t *testing.T) {
	v, _ := newTestVault(t)
	ct := v.SealString("x", "message:1:subject")

	if _, err := v.OpenString(ct, "message:2:subject"); !errors.Is(err, ErrCorrupted) {
		t.Fatal("un chiffré déplacé vers un autre contexte doit être rejeté")
	}
	ct[len(ct)-1] ^= 1
	if _, err := v.OpenString(ct, "message:1:subject"); !errors.Is(err, ErrCorrupted) {
		t.Fatal("un chiffré modifié doit être rejeté")
	}
	other, _ := newTestVault(t)
	if _, err := other.OpenString(v.SealString("x", "c"), "c"); !errors.Is(err, ErrCorrupted) {
		t.Fatal("une autre DEK ne doit pas déchiffrer")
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
