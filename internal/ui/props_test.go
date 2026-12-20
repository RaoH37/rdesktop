package ui

import (
	"slices"
	"testing"
	"time"

	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"

	"github.com/RaoH37/rdesktop/internal/store"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

func TestIntervalLabel(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Minute: "1 min", 5 * time.Minute: "5 min", time.Hour: "1 h",
		90 * time.Minute: "1 h 30", 24 * time.Hour: "24 h",
	} {
		if got := intervalLabel(d); got != want {
			t.Errorf("%v : %q, attendu %q", d, got, want)
		}
	}
}

func TestIntervalOptions(t *testing.T) {
	if got := intervalOptions(5 * time.Minute); !slices.Equal(got, syncIntervalChoices) {
		t.Fatalf("valeur proposée : %v", got)
	}
	got := intervalOptions(45 * time.Minute)
	if len(got) != len(syncIntervalChoices)+1 || !slices.IsSorted(got) || !slices.Contains(got, 45*time.Minute) {
		t.Fatalf("valeur hors liste : %v", got)
	}
}

func TestFolderRowSyncing(t *testing.T) {
	test.NewTempApp(t)
	r := newFolderRow(nil, nil, nil)
	r.set("2", "Réception", "", false, true)
	if !r.activity.Visible() || r.name.Text != "Réception" {
		t.Fatal("indicateur attendu pendant la synchronisation")
	}
	r.set("2", "Réception", "", false, false)
	if r.activity.Visible() {
		t.Fatal("indicateur visible après la synchronisation")
	}
}

func TestFolderRowIcon(t *testing.T) {
	test.NewTempApp(t)
	r := newFolderRow(nil, nil, nil)
	r.set("2", "Réception", "", true, false)
	if r.icon.Resource.Name() != theme.FolderOpenIcon().Name() {
		t.Fatalf("déplié : icône %q", r.icon.Resource.Name())
	}
	r.set("2", "Réception", "", false, false)
	if r.icon.Resource.Name() != theme.FolderIcon().Name() {
		t.Fatalf("replié : icône %q", r.icon.Resource.Name())
	}
}

func TestSplitDelete(t *testing.T) {
	ms := []appsync.Header{{ID: "1", FolderID: "2"}, {ID: "2", FolderID: store.TrashFolderID}, {ID: "3", FolderID: "5"}}
	ids := func(hs []appsync.Header) []string { return headerIDs(hs) }

	trash, perm := splitDelete(ms, false)
	if !slices.Equal(ids(trash), []string{"1", "3"}) || !slices.Equal(ids(perm), []string{"2"}) {
		t.Fatalf("corbeille : %v / %v", ids(trash), ids(perm))
	}
	trash, perm = splitDelete(ms, true)
	if len(trash) != 0 || !slices.Equal(ids(perm), []string{"1", "2", "3"}) {
		t.Fatalf("direct : %v / %v", ids(trash), ids(perm))
	}
}

func TestDeleteQuestion(t *testing.T) {
	for _, tc := range []struct {
		perm, trash int
		want        string
	}{
		{1, 0, "Ce message sera supprimé définitivement, sur le serveur aussi.\nContinuer ?"},
		{3, 0, "Ces 3 messages seront supprimés définitivement, sur le serveur aussi.\nContinuer ?"},
		{1, 2, "Ce message sera supprimé définitivement, sur le serveur aussi.\nLes 2 messages qui ne sont pas dans la corbeille y seront mis.\nContinuer ?"},
	} {
		if got := deleteQuestion(tc.perm, tc.trash); got != tc.want {
			t.Errorf("%d/%d : %q", tc.perm, tc.trash, got)
		}
	}
}

func TestDomainColorChoices(t *testing.T) {
	if got := domainColorChoices("3"); len(got) != 10 || got[0] != "" || got[9] != "9" {
		t.Fatalf("palette : %v", got)
	}
	if got := domainColorChoices("#00aa00"); len(got) != 11 || got[10] != "#00aa00" {
		t.Fatalf("personnalisée : %v", got)
	}
}
