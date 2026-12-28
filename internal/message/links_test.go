package message

import (
	"strings"
	"testing"
)

// linkTexts : texte et URL de chaque lien.
func linkTexts(text string, links []Link) [][2]string {
	var out [][2]string
	for _, l := range links {
		out = append(out, [2]string{text[l.Start:l.End], l.URL})
	}
	return out
}

func sameLinks(t *testing.T, text string, links []Link, want [][2]string) {
	t.Helper()
	got := linkTexts(text, links)
	if len(got) != len(want) {
		t.Fatalf("liens = %q, attendu %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("liens = %q, attendu %q", got, want)
		}
	}
}

func TestFindLinks(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want [][2]string
	}{
		{"voir https://example.test/a?b=1&c=2.", [][2]string{{"https://example.test/a?b=1&c=2", "https://example.test/a?b=1&c=2"}}},
		{"(http://example.test/x) et www.example.test, fin", [][2]string{
			{"http://example.test/x", "http://example.test/x"}, {"www.example.test", "https://www.example.test"}}},
		{"wiki https://example.test/A_(b) !", [][2]string{{"https://example.test/A_(b)", "https://example.test/A_(b)"}}},
		{"<https://example.test/é>", [][2]string{{"https://example.test/é", "https://example.test/%C3%A9"}}},
		{"HTTPS://Example.test/", [][2]string{{"HTTPS://Example.test/", "https://Example.test/"}}},
		{"rien : ftp://example.test, javascript:alert(1), http://, https://user@example.test/", nil},
		{"mot.www.example.test", nil},
	} {
		sameLinks(t, tc.in, findLinks(tc.in, nil), tc.want)
	}
}

func TestHTMLLinks(t *testing.T) {
	in := `<p>Bonjour,</p><p>Cliquez <a class="x" href="https://example.test/a?x=1&amp;y=2">  ici
	</a> ou <A HREF='http://example.test/b'><b>là-bas</b></A>.</p>
	<a href="javascript:alert(1)">piège</a> <a href="https://example.test/img"><img src="x"></a>
	<a href=https://example.test/c>sans guillemets</a> https://example.test/d`
	text, anchors := htmlToText(in)
	want := "Bonjour,\n\nCliquez ici ou là-bas.\npiège sans guillemets https://example.test/d"
	if text != want {
		t.Fatalf("texte = %q\nattendu  %q", text, want)
	}
	sameLinks(t, text, anchors, [][2]string{
		{"ici", "https://example.test/a?x=1&y=2"},
		{"là-bas", "http://example.test/b"},
		{"sans guillemets", "https://example.test/c"},
	})
	// Adresse écrite dans le texte : ajoutée aux liens du HTML.
	sameLinks(t, text, findLinks(text, anchors), [][2]string{
		{"ici", "https://example.test/a?x=1&y=2"},
		{"là-bas", "http://example.test/b"},
		{"sans guillemets", "https://example.test/c"},
		{"https://example.test/d", "https://example.test/d"},
	})
}

func TestHTMLLinkTextIsURL(t *testing.T) {
	// Le texte est une adresse, le lien en vise une autre : un seul lien, vers
	// la vraie cible (l'UI signale la différence).
	text, anchors := htmlToText(`<a href="https://evil.example.test/">https://bank.example.test/</a>`)
	sameLinks(t, text, findLinks(text, anchors), [][2]string{{"https://bank.example.test/", "https://evil.example.test/"}})
}

func TestHTMLLinksBroken(t *testing.T) {
	// Lien jamais fermé, fermeture seule, liens imbriqués, entité d'un
	// caractère privé (repère) : jamais de plage hors du texte.
	for _, in := range []string{
		`<a href="https://example.test/">début sans fin`,
		`fin seule</a> texte`,
		`<a href="https://example.test/1">un <a href="https://example.test/2">deux</a> trois`,
		`<a href="https://example.test/">x &#57344; y</a>`,
		"<a href=\"https://example.test/\"> z</a>",
	} {
		text, anchors := htmlToText(in)
		for _, l := range anchors {
			if l.Start < 0 || l.End > len(text) || l.Start >= l.End {
				t.Fatalf("%q : plage %d-%d hors de %q", in, l.Start, l.End, text)
			}
		}
		if strings.ContainsAny(text, "\uE000\uE001") {
			t.Fatalf("%q : repère dans le texte %q", in, text)
		}
	}
}

func TestParseLinks(t *testing.T) {
	m := parseFile(t, "html_latin1.eml")
	sameLinks(t, m.Text, m.Links, [][2]string{{"lien", "https://example.test"}})

	raw := "Subject: x\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nVoir https://example.test/doc.\r\n"
	m, err := Parse(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	sameLinks(t, m.Text, m.Links, [][2]string{{"https://example.test/doc", "https://example.test/doc"}})
}
