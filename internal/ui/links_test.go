package ui

import (
	"strings"
	"testing"

	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/message"
)

func TestLinkSegments(t *testing.T) {
	text := "Voir ici et https://example.test/b."
	links := []message.Link{
		{Start: 5, End: 8, URL: "https://example.test/a"},
		{Start: 12, End: 34, URL: "https://example.test/b"},
		{Start: 6, End: 9, URL: "https://example.test/chevauche"}, // ignoré
	}
	var shown, target string
	segs := linkSegments(text, links, func(s, u string) { shown, target = s, u })
	var parts []string
	for _, s := range segs {
		switch s := s.(type) {
		case *widget.TextSegment:
			parts = append(parts, s.Text)
		case *widget.HyperlinkSegment:
			parts = append(parts, "["+s.Text+"]")
		}
	}
	if got := strings.Join(parts, "|"); got != "Voir |[ici]| et |[https://example.test/b]|." {
		t.Fatalf("segments = %q", got)
	}
	segs[1].(*widget.HyperlinkSegment).OnTapped()
	if shown != "ici" || target != "https://example.test/a" {
		t.Fatalf("clic : %q → %q", shown, target)
	}
}

func TestLinkWarning(t *testing.T) {
	for _, tc := range []struct {
		shown, target string
		warn          bool
	}{
		{"ici", "https://evil.example.test/", false},
		{"https://bank.example.test/login", "https://evil.example.test/", true},
		{"bank.example.test", "https://evil.example.test/", true},
		{"www.example.test", "https://example.test/page", false},
		{"https://Example.test", "https://example.test/x", false},
		{"Voir le site example.test", "https://evil.example.test/", false}, // phrase : pas une adresse
	} {
		if got := linkWarning(tc.shown, tc.target) != ""; got != tc.warn {
			t.Errorf("%q → %q : avertissement %v", tc.shown, tc.target, got)
		}
	}
}

func TestBreakLong(t *testing.T) {
	if got := breakLong("abcdefg", 3, 100); got != "abc\ndef\ng" {
		t.Fatalf("coupure = %q", got)
	}
	if got := breakLong("abcdefg", 10, 4); got != "abcd…" {
		t.Fatalf("abrégé = %q", got)
	}
}

func TestReaderLinks(t *testing.T) {
	test.NewTempApp(t)
	r := newMessageReader(&controller{})
	msg := &message.Message{Text: "Voir https://example.test/a", Links: []message.Link{{Start: 5, End: 27, URL: "https://example.test/a"}}}

	r.show(nil, "1", msg) // option désactivée : comme avant
	if !r.text.Visible() || r.rich.Visible() || r.linkMode.Visible() || r.text.Text != msg.Text {
		t.Fatal("sans l'option : texte sélectionnable attendu, sans bouton")
	}

	r.links = true // option activée (Session.ClickableLinks)
	r.show(nil, "1", msg)
	if r.text.Visible() || !r.rich.Visible() || len(r.rich.Segments) != 2 || r.linkMode.Text != "Sélectionner le texte" {
		t.Fatalf("avec l'option : liens attendus (%d segments, bouton %q)", len(r.rich.Segments), r.linkMode.Text)
	}
	test.Tap(r.linkMode)
	if !r.text.Visible() || r.rich.Visible() || r.text.Text != msg.Text || r.linkMode.Text != "Afficher les liens" {
		t.Fatal("« Sélectionner le texte » : texte sélectionnable attendu")
	}
	test.Tap(r.linkMode)
	if !r.rich.Visible() {
		t.Fatal("« Afficher les liens » : liens attendus")
	}

	// Message sans lien : texte sélectionnable, pas de bouton.
	r.show(nil, "2", &message.Message{Text: "rien"})
	if !r.text.Visible() || r.linkMode.Visible() {
		t.Fatal("message sans lien : texte sélectionnable attendu")
	}
}
