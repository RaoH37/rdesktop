package message

import (
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Link : lien du texte affiché, sur Text[Start:End] (octets). URL est
// toujours en http ou https, avec un hôte. Le texte peut différer de l'URL
// (lien d'un mail HTML) : l'UI montre l'URL avant de l'ouvrir.
type Link struct {
	Start, End int
	URL        string
}

// maxLinks : au-delà, les liens suivants restent du texte simple.
const maxLinks = 2000

// reBareURL : adresse écrite dans le texte (http://, https:// ou www.).
var reBareURL = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s<>"]+`)

// findLinks repère les adresses http(s) et www. écrites dans s, hors des
// plages déjà prises (liens du HTML), et les ajoute à taken. Le résultat est
// trié par position.
func findLinks(s string, taken []Link) []Link {
	links := slices.Clone(taken)
	for _, m := range reBareURL.FindAllStringIndex(s, -1) {
		if len(links) >= maxLinks {
			break
		}
		start, end := m[0], m[0]+len(trimURLEnd(s[m[0]:m[1]]))
		if prev, _ := utf8.DecodeLastRuneInString(s[:start]); start > 0 && (isWordRune(prev) || strings.ContainsRune("./@-", prev)) {
			continue // milieu d'un mot ou d'un nom (mot.www.exemple, a/https://…)
		}
		if overlaps(taken, start, end) {
			continue
		}
		raw := s[start:end]
		if strings.HasPrefix(strings.ToLower(raw), "www.") {
			raw = "https://" + raw
		}
		if u, ok := webURL(raw); ok {
			links = append(links, Link{Start: start, End: end, URL: u})
		}
	}
	slices.SortFunc(links, func(a, b Link) int { return a.Start - b.Start })
	return links
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }

func overlaps(links []Link, start, end int) bool {
	for _, l := range links {
		if start < l.End && l.Start < end {
			return true
		}
	}
	return false
}

// trimURLEnd retire la ponctuation qui suit une adresse dans une phrase
// (« voir https://exemple.test/a. »), et une parenthèse fermante qui n'a pas
// été ouverte dans l'adresse (« (https://exemple.test) »).
func trimURLEnd(s string) string {
	for s != "" {
		r, size := utf8.DecodeLastRuneInString(s)
		switch {
		case strings.ContainsRune(".,;:!?'*»›", r):
		case r == ')' && strings.Count(s, "(") < strings.Count(s, ")"):
		case r == ']' && strings.Count(s, "[") < strings.Count(s, "]"):
		default:
			return s
		}
		s = s[:len(s)-size]
	}
	return s
}

// webURL valide une adresse http(s) avec un hôte ; renvoie sa forme normalisée.
func webURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return "", false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return "", false
	}
	u.Scheme = strings.ToLower(u.Scheme)
	return u.String(), true
}

// Repères des liens du HTML pendant sa réduction en texte : caractères
// d'usage privé, retirés du mail avant (ils n'y signifient rien).
const (
	linkOpen  = '\uE000'
	linkClose = '\uE001'
)

var (
	reAnchorOpen  = regexp.MustCompile(`(?is)<a\b([^>]*)>`)
	reAnchorClose = regexp.MustCompile(`(?i)</a\s*>`)
	reHref        = regexp.MustCompile(`(?is)(?:^|\s)href\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))`)
	linkMarks     = strings.NewReplacer(string(linkOpen), "", string(linkClose), "")
)

// markAnchors remplace les balises <a href> par les repères linkOpen et
// linkClose, et renvoie l'adresse de chaque lien, dans l'ordre (non validée).
func markAnchors(s string) (string, []string) {
	var hrefs []string
	s = reAnchorOpen.ReplaceAllStringFunc(s, func(tag string) string {
		href := ""
		if m := reHref.FindStringSubmatch(tag); m != nil {
			href = html.UnescapeString(m[1] + m[2] + m[3])
		}
		hrefs = append(hrefs, href)
		return string(linkOpen)
	})
	return reAnchorClose.ReplaceAllString(s, string(linkClose)), hrefs
}

// anchorLinks situe dans text les liens repérés dans marked. text est
// tidyText(marked sans repères) : la mise en forme ne retire ou ne remplace
// que des espaces, si bien que le n-ième caractère non blanc est le même dans
// les deux. Les liens sans texte, mal formés ou hors http(s) sont ignorés ;
// des repères en nombre inattendu (entité HTML d'un caractère privé) font
// tout ignorer.
func anchorLinks(marked string, hrefs []string, text string) []Link {
	if strings.Count(marked, string(linkOpen)) != len(hrefs) {
		return nil
	}
	// Position (octets) dans text de chaque caractère non blanc.
	var pos []int
	for i, r := range text {
		if !unicode.IsSpace(r) {
			pos = append(pos, i)
		}
	}
	var links []Link
	n, open, start := 0, -1, 0 // caractères non blancs vus, lien ouvert
	closeAt := func(end int) {
		if open < 0 {
			return
		}
		u, ok := webURL(hrefs[open])
		open = -1
		if !ok || end <= start || end > len(pos) || len(links) >= maxLinks {
			return
		}
		last := pos[end-1]
		_, size := utf8.DecodeRuneInString(text[last:])
		links = append(links, Link{Start: pos[start], End: last + size, URL: u})
	}
	idx := 0
	for _, r := range marked {
		switch {
		case r == linkOpen:
			closeAt(n) // lien imbriqué (invalide) : le précédent s'arrête là
			open, start = idx, n
			idx++
		case r == linkClose:
			closeAt(n)
		case !unicode.IsSpace(r):
			n++
		}
	}
	return links // un lien jamais fermé est ignoré
}
