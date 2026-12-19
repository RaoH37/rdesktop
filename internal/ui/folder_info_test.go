package ui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

func TestSyncedText(t *testing.T) {
	now := time.Date(2026, 12, 19, 15, 0, 0, 0, time.Local)
	for at, want := range map[time.Time]string{
		{}: "jamais",
		time.Date(2026, 12, 19, 14, 32, 0, 0, time.Local): "aujourd'hui à 14:32",
		time.Date(2026, 12, 18, 9, 5, 0, 0, time.Local):   "hier à 09:05",
		time.Date(2026, 11, 12, 18, 0, 0, 0, time.Local):  "12/11/2026 à 18:00",
	} {
		if got := syncedText(at, now); got != want {
			t.Errorf("%v : %q, attendu %q", at, got, want)
		}
	}
}

func TestColorText(t *testing.T) {
	for in, want := range map[string]string{"": "aucune", "5": "rouge", "9": "orange", "#3366CC": "personnalisée (#3366CC)"} {
		if got := colorText(in); got != want {
			t.Errorf("%q : %q, attendu %q", in, got, want)
		}
	}
}

func TestFolderInfoShow(t *testing.T) {
	test.NewTempApp(t)
	h := &homeScreen{folders: newFolderTree([]appsync.Folder{
		{ID: "2", ParentID: "1", Name: "Inbox", Count: 42, Unread: 3, Color: "5"},
		{ID: "257", ParentID: "2", Name: "Projets"},
		{ID: "258", ParentID: "2", Name: "Factures", Color: "#3366CC"},
	})}
	v := newFolderInfo(h)
	if !v.show("2") {
		t.Fatal("dossier non affiché")
	}
	if v.title.Text != "Réception" || v.count.Text != "42" || v.unread.Text != "3" ||
		v.children.Text != "2" || v.synced.Text != "jamais" || v.colorTxt.Text != "rouge" {
		t.Fatalf("vue = %q %q %q %q %q %q", v.title.Text, v.count.Text, v.unread.Text, v.children.Text, v.synced.Text, v.colorTxt.Text)
	}
	if n := len(v.swatches.Objects); n != 10 { // aucune + 9 couleurs
		t.Fatalf("%d pastilles", n)
	}
	v.show("258") // couleur personnalisée : une pastille de plus
	if n := len(v.swatches.Objects); n != 11 || !v.swatches.Objects[10].(*swatch).selected {
		t.Fatalf("couleur personnalisée : %d pastilles", n)
	}
	if v.show("999") {
		t.Fatal("dossier absent affiché")
	}
}

// Bloc de titre (compte, Tags) : texte affiché, clic droit transmis avec sa position.
func TestSectionHeader(t *testing.T) {
	test.NewTempApp(t)
	var got fyne.Position
	menus := 0
	a := newSectionHeader(theme.AccountIcon(), "alice@example.test", func(pos fyne.Position) { menus++; got = pos })
	if a.name.Text != "alice@example.test" {
		t.Fatalf("adresse = %q", a.name.Text)
	}
	a.TappedSecondary(&fyne.PointEvent{AbsolutePosition: fyne.NewPos(10, 20)})
	if menus != 1 || got != fyne.NewPos(10, 20) {
		t.Fatalf("menu : %d %v", menus, got)
	}
}
