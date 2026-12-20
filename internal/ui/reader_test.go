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

func TestSourceText(t *testing.T) {
	raw := []byte("Subject: caf\xe9\r\n\r\nligne 1\r\nligne 2\n")
	if got := sourceText(raw); got != "Subject: caf�\n\nligne 1\nligne 2\n" {
		t.Fatalf("%q", got)
	}
}

func TestSourceRows(t *testing.T) {
	rows := sourceRows("a\tb\n\tc\n")
	if len(rows) != 3 || len(rows[2].Cells) != 0 {
		t.Fatalf("%d lignes", len(rows))
	}
	line := func(r int) string {
		var b []rune
		for _, c := range rows[r].Cells {
			b = append(b, c.Rune)
		}
		return string(b)
	}
	if line(0) != "a       b" || line(1) != "        c" {
		t.Fatalf("%q, %q", line(0), line(1))
	}
}
