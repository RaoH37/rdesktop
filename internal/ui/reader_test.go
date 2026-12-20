package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/test"

	"github.com/RaoH37/rdesktop/internal/message"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// badgeTexts : textes des badges d'une ligne de destinataires.
func badgeTexts(r *recipientRow) []string {
	var out []string
	for _, o := range r.badges.Objects {
		out = append(out, o.(*addressBadge).text)
	}
	return out
}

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
	if len(r.toRow.badges.Objects) != 1 || len(r.ccRow.badges.Objects) != 1 || !r.ccRow.row.Visible() {
		t.Fatalf("À %v, Cc %v (visible %v)", badgeTexts(r.toRow), badgeTexts(r.ccRow), r.ccRow.row.Visible())
	}
}

// Un clic sur le titre « À » (lui seul) déplie la ligne (tous les badges),
// un autre la replie ; un nouveau message la replie. La loupe d'un badge
// lance la recherche de son adresse.
func TestRecipientRow(t *testing.T) {
	test.NewTempApp(t)
	changed := 0
	var searched []appsync.Address
	r := newRecipientRow("À", func() { changed++ }, func(a appsync.Address) { searched = append(searched, a) })
	as := []appsync.Address{{Name: "Alice", Email: "alice@example.test"}, {Email: "bob@example.test"}}
	r.set(as, true)
	if r.head.Text != "À (2) :" || r.flow.maxRows != 1 ||
		!slices.Equal(badgeTexts(r), []string{"Alice <alice@example.test>", "bob@example.test"}) {
		t.Fatalf("replié : %q %v", r.head.Text, badgeTexts(r))
	}
	test.Tap(r.head)
	if !r.open || r.flow.maxRows != 0 || changed != 1 {
		t.Fatalf("déplié : %v %d", r.open, changed)
	}
	r.set(as, false) // .eml lu : reste déplié
	if !r.open {
		t.Fatal("replié par la lecture du .eml")
	}
	test.Tap(r.head)
	if r.open || changed != 2 {
		t.Fatal("second clic : non replié")
	}

	test.Tap(r.badges.Objects[1].(*addressBadge).icon)
	if len(searched) != 1 || searched[0] != as[1] {
		t.Fatalf("loupe : %v", searched)
	}
	if _, ok := any(r.badges.Objects[0]).(fyne.Tappable); ok {
		t.Fatal("seule la loupe du badge doit être cliquable")
	}

	r.open = true
	r.set(as, true)
	if r.open {
		t.Fatal("nouveau message : non replié")
	}
	r.set(as[:1], true)
	test.Tap(r.head)
	if r.open || r.head.Text != "À :" || changed != 2 || r.head.Cursor() != desktop.DefaultCursor {
		t.Fatal("une seule adresse : rien à déplier")
	}
}

// Dépliée, une longue liste défile au-delà de maxOpenRows lignes.
func TestRecipientRowLong(t *testing.T) {
	test.NewTempApp(t)
	r := newRecipientRow("À", nil, nil)
	many := make([]appsync.Address, 60)
	for i := range many {
		many[i] = appsync.Address{Email: fmt.Sprintf("utilisateur%d@example.test", i)}
	}
	r.set(many, true)
	w := test.NewWindow(r.row)
	w.Resize(fyne.NewSize(500, 400))
	r.updateHeight()
	if r.scroll != nil {
		t.Fatal("repliée : pas de défilement")
	}
	one := r.area.MinSize().Height
	test.Tap(r.head)
	w.Resize(fyne.NewSize(500, 401)) // mise en page avec la ligne dépliée
	r.updateHeight()
	full := r.flow.height(r.badges.Objects, r.flow.width)
	if r.scroll == nil {
		t.Fatal("dépliée : défilement attendu")
	}
	if h := r.area.MinSize().Height; h <= 3*one || h >= full {
		t.Fatalf("dépliée : %v (une ligne %v, tout %v)", h, one, full)
	}
}

func TestFitText(t *testing.T) {
	test.NewTempApp(t)
	s := "Alice Martin <alice@example.test>"
	full := fyne.MeasureText(s, 12, fyne.TextStyle{}).Width
	if fitText(s, full, 12) != s {
		t.Fatal("texte qui tient : raccourci")
	}
	got := fitText(s, full/2, 12)
	if !strings.HasSuffix(got, "…") || fyne.MeasureText(got, 12, fyne.TextStyle{}).Width > full/2 {
		t.Fatalf("raccourci : %q", got)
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

// Les badges des adresses du domaine du compte prennent sa couleur.
func TestReaderAccent(t *testing.T) {
	test.NewTempApp(t)
	r := newMessageReader(&controller{})
	r.domain, r.domainColor = "example.test", "5"
	r.toRow.set([]appsync.Address{{Email: "Bob@EXAMPLE.test"}, {Email: "zoe@ailleurs.test"}, {Name: "Sans adresse"}}, true)
	b := r.toRow.badges.Objects
	if b[0].(*addressBadge).accent != folderPalette[5] || b[1].(*addressBadge).accent != nil || b[2].(*addressBadge).accent != nil {
		t.Fatal("accent : même domaine seulement")
	}
	r.domainColor = ""
	r.toRow.set(r.toRow.addrs, false)
	if r.toRow.badges.Objects[0].(*addressBadge).accent != nil {
		t.Fatal("sans couleur : pas d'accent")
	}
	r.fromRow.set(fromAddresses(appsync.Address{}), true)
	if len(r.fromRow.badges.Objects) != 0 || r.fromRow.row.Visible() {
		t.Fatal("expéditeur inconnu : ligne masquée")
	}
}

// Une ligne sans adresse (« À » vide, sans Cc…) n'est pas affichée.
func TestRecipientRowHiddenWhenEmpty(t *testing.T) {
	test.NewTempApp(t)
	r := newMessageReader(&controller{})
	r.toRow.set(nil, true)
	r.ccRow.set(nil, true)
	if r.toRow.row.Visible() || r.ccRow.row.Visible() {
		t.Fatal("lignes vides affichées")
	}
	r.toRow.set([]appsync.Address{{Email: "bob@example.test"}}, false)
	if !r.toRow.row.Visible() || r.ccRow.row.Visible() {
		t.Fatal("À rempli par le .eml : ligne affichée")
	}
}
