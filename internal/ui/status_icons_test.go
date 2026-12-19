package ui

import (
	"slices"
	"testing"

	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

func TestMessageStatuses(t *testing.T) {
	for flags, want := range map[string][]messageStatus{
		"":       nil,
		"u":      nil, // non lu : déjà signalé par le gras et la pastille
		"f":      {statusFlagged},
		"!far":   {statusUrgent, statusFlagged, statusAttachment, statusReplied},
		"w?":     {statusForwarded, statusLowPriority},
		"uasrdw": {statusAttachment, statusReplied, statusForwarded},
	} {
		if got := messageStatuses(appsync.Header{Flags: flags}); !slices.Equal(got, want) {
			t.Errorf("%q : %v, attendu %v", flags, got, want)
		}
	}
	for s := messageStatus(0); s < statusCount; s++ {
		if s.icon() == nil {
			t.Errorf("état %d sans icône", s)
		}
	}
}
