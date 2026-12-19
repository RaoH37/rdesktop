package ui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2/test"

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

// Le compte est en tête de l'arbre, ses dossiers de premier niveau dessous.
func TestTreeAccountNode(t *testing.T) {
	test.NewTempApp(t)
	h := &homeScreen{folders: newFolderTree([]appsync.Folder{
		{ID: "2", ParentID: "1", Name: "Inbox"},
		{ID: "257", ParentID: "2", Name: "Projets"},
		{ID: "259", ParentID: "1", Name: "Perso"},
	})}
	if got := h.treeChildren(""); len(got) != 1 || got[0] != userRootID {
		t.Fatalf("racine = %v", got)
	}
	if got := h.treeChildren(userRootID); len(got) != 2 || got[0] != "2" || got[1] != "259" {
		t.Fatalf("compte = %v", got)
	}
	if got := h.treeChildren("2"); len(got) != 1 || got[0] != "257" {
		t.Fatalf("Réception = %v", got)
	}

	r := newFolderRow(nil, nil, nil)
	r.setAccount("alice@example.test")
	if r.id != userRootID || r.name.Text != "alice@example.test" || !r.name.TextStyle.Bold {
		t.Fatalf("ligne du compte : %q %q", r.id, r.name.Text)
	}
	r.set("2", "Réception", "", false, false) // ligne recyclée
	if r.name.TextStyle.Bold {
		t.Fatal("style du compte resté sur un dossier")
	}
}
