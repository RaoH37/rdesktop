package message

import (
	"io"
	"strings"
	"unicode/utf8"
)

// La stdlib ne décode que l'UTF-8 : les jeux de caractères les plus courants
// du courrier en français sont traduits à la main (sans golang.org/x/text).

// cp1252 : caractères de Windows-1252 entre 0x80 et 0x9F. Les autres octets
// valent le même point de code (ISO-8859-1). Les positions non définies sont
// conservées telles quelles, comme le fait le WHATWG.
var cp1252 = [32]rune{
	0x20AC, 0x0081, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0x008D, 0x017D, 0x008F,
	0x0090, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x009D, 0x017E, 0x0178,
}

// latin9 : différences d'ISO-8859-15 par rapport à ISO-8859-1.
var latin9 = map[byte]rune{
	0xA4: 0x20AC, 0xA6: 0x0160, 0xA8: 0x0161, 0xB4: 0x017D,
	0xB8: 0x017E, 0xBC: 0x0152, 0xBD: 0x0153, 0xBE: 0x0178,
}

type charsetKind int

const (
	charsetUnknown charsetKind = iota
	charsetUTF8
	charsetWindows1252 // aussi ISO-8859-1, que les navigateurs lisent ainsi
	charsetLatin9
)

func lookupCharset(name string) charsetKind {
	name = strings.ToLower(strings.Trim(strings.TrimSpace(name), `"'`))
	switch name {
	case "", "utf-8", "utf8", "us-ascii", "ascii", "ansi_x3.4-1968":
		return charsetUTF8
	case "iso-8859-1", "iso8859-1", "iso_8859-1", "latin1", "l1", "iso-ir-100",
		"windows-1252", "cp1252", "x-cp1252":
		return charsetWindows1252
	case "iso-8859-15", "iso8859-15", "iso_8859-15", "latin-9", "latin9", "l9":
		return charsetLatin9
	}
	return charsetUnknown
}

// decodeCharset convertit b en texte. known vaut false si le jeu de
// caractères n'est pas géré : les octets invalides deviennent alors U+FFFD.
func decodeCharset(name string, b []byte) (s string, known bool) {
	switch lookupCharset(name) {
	case charsetUTF8:
		if utf8.Valid(b) {
			return string(b), true
		}
		// Étiquette fausse, fréquente : du Windows-1252 annoncé en UTF-8/ASCII.
		return decode8bit(b, false), true
	case charsetWindows1252:
		return decode8bit(b, false), true
	case charsetLatin9:
		return decode8bit(b, true), true
	}
	return strings.ToValidUTF8(string(b), "�"), false
}

func decode8bit(b []byte, isLatin9 bool) string {
	var sb strings.Builder
	sb.Grow(len(b) + len(b)/8)
	for _, c := range b {
		switch {
		case c < 0x80:
			sb.WriteByte(c)
		case isLatin9:
			if r, ok := latin9[c]; ok {
				sb.WriteRune(r)
			} else {
				sb.WriteRune(rune(c))
			}
		case c < 0xA0:
			sb.WriteRune(cp1252[c-0x80])
		default:
			sb.WriteRune(rune(c))
		}
	}
	return sb.String()
}

// charsetReader sert à mime.WordDecoder pour les en-têtes encodés.
func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	b, err := io.ReadAll(io.LimitReader(input, 1<<20))
	if err != nil {
		return nil, err
	}
	s, _ := decodeCharset(charset, b)
	return strings.NewReader(s), nil
}
