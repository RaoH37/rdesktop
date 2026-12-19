package ui

import (
	"slices"
	"testing"
	"time"

	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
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
