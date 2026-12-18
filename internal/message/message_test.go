package message

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
)

func parseFile(t *testing.T, name string) *Message {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMixed(t *testing.T) {
	m := parseFile(t, "mixed.eml")
	if m.Subject != "Réunion de lundi" {
		t.Errorf("objet = %q", m.Subject)
	}
	if len(m.From) != 1 || m.From[0] != (Address{"Alice Martîn", "alice@example.test"}) {
		t.Errorf("de = %v", m.From)
	}
	if len(m.To) != 2 || m.To[1].Email != "carol@example.test" {
		t.Errorf("à = %v", m.To)
	}
	if len(m.Cc) != 1 || m.Cc[0].Name != "Danièle" {
		t.Errorf("cc = %v", m.Cc)
	}
	if m.Date.IsZero() || m.Date.UTC().Hour() != 8 {
		t.Errorf("date = %v", m.Date)
	}
	want := "Bonjour Bob,\n\nLa réunion est déplacée à 14 h. Voici une ligne très longue coupée.\n\n> cité"
	if m.Text != want || m.FromHTML {
		t.Errorf("texte = %q (html %v)", m.Text, m.FromHTML)
	}
	if len(m.Attachments) != 1 {
		t.Fatalf("pièces jointes = %+v", m.Attachments)
	}
	a := m.Attachments[0]
	if a.Part != "2" || a.Filename != "compte rendu été.pdf" || a.ContentType != "application/pdf" || a.Size != 18 || a.Inline {
		t.Errorf("pièce jointe = %+v", a)
	}

	f, _ := os.Open("testdata/mixed.eml")
	defer f.Close()
	var buf bytes.Buffer
	if err := ExtractPart(f, "2", &buf); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "%PDF-1.4\n% fictif\n" {
		t.Errorf("contenu = %q", buf.String())
	}
	f.Seek(0, 0)
	if err := ExtractPart(f, "9", &buf); !errors.Is(err, ErrPartNotFound) {
		t.Errorf("partie absente : %v", err)
	}
}

func TestHTMLOnlyLatin1(t *testing.T) {
	m := parseFile(t, "html_latin1.eml")
	if !m.FromHTML {
		t.Fatal("FromHTML attendu")
	}
	want := "Titre été\n\nPremier paragraphe, sur deux lignes.\n\n• un\n• deux & trois\nlien"
	if m.Text != want {
		t.Errorf("texte = %q\nattendu  %q", m.Text, want)
	}
	for _, bad := range []string{"alert", "color", "tracker", "commentaire"} {
		if strings.Contains(m.Text, bad) {
			t.Errorf("le texte contient %q", bad)
		}
	}
}

func TestMislabeledCharset(t *testing.T) {
	m := parseFile(t, "plain_cp1252.eml")
	if m.Subject != "Café" || m.Text != "Prix : 10 €" || m.Unsupported {
		t.Errorf("objet = %q, texte = %q, non géré = %v", m.Subject, m.Text, m.Unsupported)
	}
	if len(m.Attachments) != 0 {
		t.Errorf("pièces jointes = %v", m.Attachments)
	}
}

func TestBroken(t *testing.T) {
	m := parseFile(t, "broken.eml")
	if m.Text != "abc" || !m.Unsupported {
		t.Errorf("texte = %q, non géré = %v", m.Text, m.Unsupported)
	}
	if len(m.Attachments) != 1 || !m.Attachments[0].Inline || m.Attachments[0].Size != 8 ||
		m.Attachments[0].Filename != "partie-2.png" {
		t.Errorf("pièces jointes = %+v", m.Attachments)
	}
}

func TestTruncated(t *testing.T) {
	body := strings.Repeat("é", MaxText) // 2 octets par caractère
	m, err := Parse(strings.NewReader("Subject: x\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + body))
	if err != nil {
		t.Fatal(err)
	}
	if !m.Truncated || len(m.Text) > MaxText || !strings.HasSuffix(m.Text, "é") {
		t.Errorf("tronqué = %v, longueur = %d", m.Truncated, len(m.Text))
	}
}

func TestDeepNestingBounded(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("Subject: x\r\n")
	for i := range 100 {
		sb.WriteString("Content-Type: multipart/mixed; boundary=b" + strings.Repeat("x", i) + "\r\n\r\n--b" + strings.Repeat("x", i) + "\r\n")
	}
	sb.WriteString("Content-Type: text/plain\r\n\r\nfond\r\n")
	if _, err := Parse(strings.NewReader(sb.String())); err != nil {
		t.Fatal(err)
	}
}

func TestCharsets(t *testing.T) {
	for _, tc := range []struct {
		charset string
		in      []byte
		want    string
		known   bool
	}{
		{"UTF-8", []byte("été"), "été", true},
		{"iso-8859-1", []byte{0xe9, 0x80}, "é€", true},
		{"ISO-8859-15", []byte{0xa4, 0xbd}, "€œ", true},
		{`"windows-1252"`, []byte{0x92, 0x85}, "’…", true},
		{"koi8-r", []byte{0xc1}, "�", false},
	} {
		got, known := decodeCharset(tc.charset, tc.in)
		if got != tc.want || known != tc.known {
			t.Errorf("%s : %q (%v), attendu %q (%v)", tc.charset, got, known, tc.want, tc.known)
		}
	}
}

func TestSafeFilename(t *testing.T) {
	for in, want := range map[string]string{
		"../../.bashrc":    ".bashrc",
		`C:\Windows\x.dll`: "x.dll",
		"a\nb.txt":         "a_b.txt",
		"..":               "piece-jointe",
		"":                 "piece-jointe",
	} {
		if got := safeFilename(in); got != want {
			t.Errorf("safeFilename(%q) = %q, attendu %q", in, got, want)
		}
	}
}
