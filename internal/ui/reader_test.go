package ui

import (
	"fmt"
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
	r.show(nil, "1", &message.Message{
		To: []message.Address{{Name: "Alice", Email: "alice@example.test"}},
		Cc: []message.Address{{Email: "bob@example.test"}},
	})
	if r.toRow.list.Text == "" || r.ccRow.list.Text == "" || !r.ccRow.row.Visible() {
		t.Fatalf("À %q, Cc %q (visible %v)", r.toRow.list.Text, r.ccRow.list.Text, r.ccRow.row.Visible())
	}
}

// Un clic sur « À » déplie la liste (une adresse par ligne), un autre la
// replie ; un nouveau message la replie.
func TestRecipientRowToggle(t *testing.T) {
	test.NewTempApp(t)
	changed := 0
	r := newRecipientRow("À", func() { changed++ })
	as := []appsync.Address{{Name: "Alice", Email: "alice@example.test"}, {Email: "bob@example.test"}}
	r.set(as, true)
	if r.head.Text != "À (2) :" || r.list.Text != "Alice <alice@example.test>, bob@example.test" {
		t.Fatalf("replié : %q %q", r.head.Text, r.list.Text)
	}
	test.Tap(r.head)
	if r.head.Text != "À (2) :" || r.list.Text != "Alice <alice@example.test>\nbob@example.test" || changed != 1 {
		t.Fatalf("déplié : %q %q (%d)", r.head.Text, r.list.Text, changed)
	}
	r.set(as, false) // .eml lu : reste déplié
	if !r.open {
		t.Fatal("replié par la lecture du .eml")
	}
	test.Tap(r.list)
	if r.open || changed != 2 {
		t.Fatal("clic sur la liste : non replié")
	}
	r.open = true
	r.set(as, true)
	if r.open {
		t.Fatal("nouveau message : non replié")
	}
	many := make([]appsync.Address, 3*maxOpenLines)
	for i := range many {
		many[i] = appsync.Address{Email: fmt.Sprintf("u%d@example.test", i)}
	}
	r.set(many, true)
	closed := r.scroll.MinSize().Height
	test.Tap(r.head)
	if h := r.scroll.MinSize().Height; h < 5*closed || h > r.list.MinSize().Height/2 {
		t.Fatalf("longue liste dépliée : %v (une ligne %v, liste %v)", h, closed, r.list.MinSize().Height)
	}
	test.Tap(r.head)
	r.set(as[:1], true)
	changed = 2
	test.Tap(r.head)
	if r.open || r.head.Text != "À :" || changed != 2 {
		t.Fatal("une seule adresse : rien à déplier")
	}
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
