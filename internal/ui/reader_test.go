package ui

import (
	"testing"

	"fyne.io/fyne/v2/test"

	"github.com/RaoH37/rdesktop/internal/message"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// Les destinataires du .eml complètent ceux de la base (vides tant que la
// synchronisation ne les fournit pas).
func TestReaderRecipientsFromEML(t *testing.T) {
	test.NewTempApp(t)
	r := newMessageReader(&controller{})
	r.id = "1"
	r.to.SetText(addressList([]appsync.Address{}))
	r.show(nil, "1", &message.Message{
		To: []message.Address{{Name: "Alice", Email: "alice@example.test"}},
		Cc: []message.Address{{Email: "bob@example.test"}},
	})
	if r.to.Text == "" || r.cc.Text == "" || !r.ccRow.Visible() {
		t.Fatalf("À %q, Cc %q (visible %v)", r.to.Text, r.cc.Text, r.ccRow.Visible())
	}
	t.Logf("À : %s ; Cc : %s", r.to.Text, r.cc.Text)
}
