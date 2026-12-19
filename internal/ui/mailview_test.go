package ui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RaoH37/rdesktop/internal/message"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

func TestFolderTree(t *testing.T) {
	tree := newFolderTree([]appsync.Folder{
		{ID: "3", ParentID: "1", Name: "Trash"},
		{ID: "300", ParentID: "1", Name: "zèbre"},
		{ID: "2", ParentID: "1", Name: "Inbox", Unread: 4},
		{ID: "301", ParentID: "1", Name: "Archives"},
		{ID: "302", ParentID: "2", Name: "Projets"},
		{ID: "5", ParentID: "1", Name: "Sent"},
	})
	if got := tree.children[""]; !slices.Equal(got, []string{"2", "5", "3", "301", "300"}) {
		t.Fatalf("racine = %v", got)
	}
	if got := tree.children["2"]; !slices.Equal(got, []string{"302"}) {
		t.Fatalf("sous Réception = %v", got)
	}
	if got := tree.label("2"); got != "Réception (4)" {
		t.Fatalf("label = %q", got)
	}
	if got := tree.label("301"); got != "Archives" {
		t.Fatalf("label = %q", got)
	}
}

func TestListDate(t *testing.T) {
	now := time.Date(2026, 12, 18, 15, 0, 0, 0, time.Local)
	for d, want := range map[time.Time]string{
		time.Date(2026, 12, 18, 9, 5, 0, 0, time.Local): "09:05",
		time.Date(2026, 2, 3, 9, 5, 0, 0, time.Local):   "3 févr.",
		time.Date(2025, 12, 18, 9, 5, 0, 0, time.Local): "18/12/2025",
	} {
		if got := listDate(d, now); got != want {
			t.Errorf("listDate(%v) = %q, attendu %q", d, got, want)
		}
	}
}

func TestListTexts(t *testing.T) {
	h := appsync.Header{FolderID: "5", Flags: "af",
		From: appsync.Address{Email: "alice@example.test"},
		To:   []appsync.Address{{Name: "Bob", Email: "bob@example.test"}}}
	if got := listCorrespondent(h); got != "À : Bob" {
		t.Fatalf("correspondant = %q", got)
	}
	h.FolderID = "2"
	if got := listCorrespondent(h); got != "alice@example.test" {
		t.Fatalf("correspondant = %q", got)
	}
	if got := listSubject(h); got != "⚑ 📎 (sans objet)" {
		t.Fatalf("objet = %q", got)
	}
	if got := addressList(h.To); got != "Bob <bob@example.test>" {
		t.Fatalf("adresses = %q", got)
	}
}

func TestSyncStatusText(t *testing.T) {
	last := time.Date(2026, 12, 18, 14, 32, 0, 0, time.Local)
	if got := syncStatusText(appsync.Status{LastSync: last}, ""); got != "● À jour à 14:32" {
		t.Fatalf("%q", got)
	}
	got := syncStatusText(appsync.Status{LastSync: last, Err: errors.New("x")}, "Serveur injoignable.")
	if !strings.HasPrefix(got, "○ Hors ligne : Serveur injoignable.") || !strings.Contains(got, "14:32") {
		t.Fatalf("%q", got)
	}
	st := appsync.Status{LastSync: last, Err: errors.New("x"), Result: appsync.Result{Pending: 2}}
	if got := syncStatusText(st, "Serveur injoignable."); !strings.HasSuffix(got, "— 2 modification(s) en attente d'envoi") {
		t.Fatalf("%q", got)
	}
}

func TestMoveTargets(t *testing.T) {
	tree := newFolderTree([]appsync.Folder{
		{ID: "2", ParentID: "1", Name: "Inbox"},
		{ID: "3", ParentID: "1", Name: "Trash"},
		{ID: "257", ParentID: "2", Name: "Projets"},
		{ID: "258", ParentID: "257", Name: "Archives"},
		{ID: "300", ParentID: "1", Name: "Factures"},
	})
	var got []string
	for _, c := range moveTargets(tree, "257") {
		got = append(got, c.ID+"="+c.Label)
	}
	want := []string{"2=Réception", "258=        Archives", "3=Corbeille", "300=Factures"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("cibles = %q", got)
	}
}

func TestReaderTexts(t *testing.T) {
	for n, want := range map[int64]string{0: "0 o", 999: "999 o", 1499: "1 Ko", 2_500_000: "2,5 Mo", 3_200_000_000: "3,2 Go"} {
		if got := humanSize(n); got != want {
			t.Errorf("humanSize(%d) = %q, attendu %q", n, got, want)
		}
	}
	if got := readerNotice(&message.Message{}); got != "" {
		t.Errorf("notice = %q", got)
	}
	got := readerNotice(&message.Message{Truncated: true, Unsupported: true})
	if got != "Message trop long, seul le début est affiché ; jeu de caractères non géré, certains caractères peuvent être mal affichés." {
		t.Errorf("notice = %q", got)
	}
	a := message.Attachment{Filename: "logo.png", Size: 12_000, Inline: true}
	if got := attachmentLabel(a); got != "📎 logo.png — 12 Ko (intégrée au message)" {
		t.Errorf("libellé = %q", got)
	}
}
