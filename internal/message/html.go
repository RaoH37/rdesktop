package message

import (
	"html"
	"regexp"
	"strings"
)

// htmlToText : repli sans golang.org/x/net/html pour les mails uniquement en
// HTML. Ne garde que le texte : aucun script n'est exécuté, aucune image ni
// ressource distante n'est chargée. Les liens gardent leur texte ; leur
// adresse n'est pas écrite dans le texte, elle est rendue à part (Link).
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

// htmlToText réduit le HTML s à son texte et renvoie aussi les liens
// <a href> http(s), situés dans ce texte.
func htmlToText(s string) (string, []Link) {
	s = linkMarks.Replace(s)
	s = reHTMLDrop.ReplaceAllString(s, "")
	s, hrefs := markAnchors(s)
	// En HTML, un retour à la ligne du source est une espace.
	s = reHTMLSpace.ReplaceAllString(s, " ")
	s = reHTMLBreak.ReplaceAllString(s, "\n")
	s = reHTMLItem.ReplaceAllString(s, "\n• ")
	s = reHTMLCell.ReplaceAllString(s, "  ")
	s = reHTMLTag.ReplaceAllString(s, "")
	marked := html.UnescapeString(s)
	text := tidyText(linkMarks.Replace(marked))
	return text, anchorLinks(marked, hrefs, text)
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
