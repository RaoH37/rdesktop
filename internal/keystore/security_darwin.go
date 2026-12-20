//go:build darwin

package keystore

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// System renvoie le trousseau du système : ici le trousseau de macOS, par la
// commande /usr/bin/security. dir n'est pas utilisé.
func System(dir string) Store { return keychain{} }

type keychain struct{}

const securityCmd = "/usr/bin/security"

// Codes de sortie de security : élément introuvable.
const errSecItemNotFound = 44

func (keychain) Get(name string) ([]byte, error) {
	out, err := exec.Command(securityCmd, "find-generic-password", "-s", Service, "-a", name, "-w").Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == errSecItemNotFound {
			return nil, ErrNotFound
		}
		return nil, errors.Join(ErrUnavailable, err)
	}
	v, err := hex.DecodeString(strings.TrimSpace(string(out)))
	if err != nil {
		return nil, errors.Join(ErrUnavailable, err)
	}
	return v, nil
}

// Set passe par le mode interactif de security (commande sur l'entrée
// standard) : le secret n'apparaît pas dans la liste des processus. Il est
// stocké en hexadécimal (aucun caractère à protéger).
func (keychain) Set(name string, secret []byte) error {
	if strings.ContainsAny(name, " \"'\\\n") {
		return fmt.Errorf("keystore: nom invalide %q", name)
	}
	cmd := exec.Command(securityCmd, "-i")
	cmd.Stdin = strings.NewReader(fmt.Sprintf("add-generic-password -U -s %s -a %s -w %s\n",
		Service, name, hex.EncodeToString(secret)))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil || stderr.Len() > 0 {
		return errors.Join(ErrUnavailable, err)
	}
	return nil
}

func (keychain) Delete(name string) error {
	err := exec.Command(securityCmd, "delete-generic-password", "-s", Service, "-a", name).Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == errSecItemNotFound {
		return nil
	}
	if err != nil {
		return errors.Join(ErrUnavailable, err)
	}
	return nil
}
