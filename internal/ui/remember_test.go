package ui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/account"
	"github.com/RaoH37/rdesktop/internal/keystore"
	"github.com/RaoH37/rdesktop/internal/store"
)

// findCheck : première case à cocher de l'écran.
func findCheck(o fyne.CanvasObject) *widget.Check {
	if ch, ok := o.(*widget.Check); ok {
		return ch
	}
	if c, ok := o.(*fyne.Container); ok {
		for _, child := range c.Objects {
			if ch := findCheck(child); ch != nil {
				return ch
			}
		}
	}
	return nil
}

// La case « Se souvenir de moi » n'apparaît qu'avec un trousseau, cochée
// pour un compte déjà mémorisé. Un compte mémorisé dont l'ouverture par le
// trousseau échoue retombe sur l'écran de connexion, avec un message.
func TestLoginRemember(t *testing.T) {
	test.NewTempApp(t)
	svc, err := account.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	w := test.NewWindow(nil)
	c := &controller{svc: svc, win: w, app: fyne.CurrentApp()}
	acc := store.Account{ID: "inconnu", Email: "alice@example.test", SOAPURL: "https://mail.example.test/service/soap"}

	c.showLogin(acc, "")
	if ch := findCheck(w.Content()); ch == nil || ch.Visible() {
		t.Fatal("sans trousseau : case masquée attendue")
	}

	svc.Keys = &keystore.Memory{}
	acc.DeviceKey = []byte{1}
	c.showLogin(acc, "")
	if ch := findCheck(w.Content()); ch == nil || !ch.Visible() || !ch.Checked {
		t.Fatal("compte mémorisé : case affichée et cochée")
	}

	c.openAccount(acc) // ID inconnu : l'ouverture par le trousseau échoue
	deadline := time.Now().Add(5 * time.Second)
	for {
		if ch := findCheck(w.Content()); ch != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("pas de retour à l'écran de connexion")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
