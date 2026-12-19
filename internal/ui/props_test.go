package ui

import (
	"slices"
	"testing"
	"time"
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
