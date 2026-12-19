package ui

import (
	"strings"
	"testing"

	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

func TestCanDropMessages(t *testing.T) {
	tree := newFolderTree([]appsync.Folder{{ID: "2", ParentID: "1"}, {ID: "300", ParentID: "2"}, {ID: "3", ParentID: "1"}})
	ms := []appsync.Header{{ID: "101", FolderID: "2"}, {ID: "102", FolderID: "2"}}
	for id, want := range map[string]bool{"300": true, "3": true, "2": false, "999": false, "": false} {
		if got := canDropMessages(ms, id, tree); got != want {
			t.Errorf("dossier %q : %v, attendu %v", id, got, want)
		}
	}
}

func TestGhostText(t *testing.T) {
	if got := ghostText("Réunion"); got != "Réunion" {
		t.Fatalf("court : %q", got)
	}
	long := strings.Repeat("é", 50)
	if got := ghostText(long); len([]rune(got)) != 40 || !strings.HasSuffix(got, "…") {
		t.Fatalf("long : %q", got)
	}
}
