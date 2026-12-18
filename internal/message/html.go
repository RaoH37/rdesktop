package message

import (
	"html"
	"regexp"
	"strings"
)

// htmlToText : repli sans golang.org/x/net/html pour les mails uniquement en
// HTML. Ne garde que le texte : aucun script n'est exécuté, aucune image ni
// ressource distante n'est chargée. Les liens gardent leur texte.
var (
	reHTMLDrop     = regexp.MustCompile(`(?is)<!--.*?-->|<(script|style|head|title|template|noscript)\b[^>]*>.*?</(script|style|head|title|template|noscript)\s*>`)
	reHTMLSpace    = regexp.MustCompile(`[\r\n\t ]+`)
	reHTMLBreak    = regexp.MustCompile(`(?i)<br\b[^>]*>|<hr\b[^>]*>|</?(p|div|tr|table|h[1-6]|ul|ol|blockquote|section|article|header|footer)\b[^>]*>`)
	reHTMLItem     = regexp.MustCompile(`(?i)<li\b[^>]*>`)
	reHTMLCell     = regexp.MustCompile(`(?i)</t[dh]\s*>`)
	reHTMLTag      = regexp.MustCompile(`(?s)<[^>]*>`)
	reInlineSpaces = regexp.MustCompile(`[ \t\x{00A0}]+`)
	reBlankLines   = regexp.MustCompile(`\n{3,}`)
)

func htmlToText(s string) string {
	s = reHTMLDrop.ReplaceAllString(s, "")
	// En HTML, un retour à la ligne du source est une espace.
	s = reHTMLSpace.ReplaceAllString(s, " ")
	s = reHTMLBreak.ReplaceAllString(s, "\n")
	s = reHTMLItem.ReplaceAllString(s, "\n• ")
	s = reHTMLCell.ReplaceAllString(s, "  ")
	s = reHTMLTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return tidyText(s)
}

// tidyText : espaces superflues, lignes vides répétées, bords.
func tidyText(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(reInlineSpaces.ReplaceAllString(l, " "))
	}
	s = strings.Join(lines, "\n")
	return strings.TrimSpace(reBlankLines.ReplaceAllString(s, "\n\n"))
}
