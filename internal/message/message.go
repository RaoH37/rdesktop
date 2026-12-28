// Package message lit un mail brut (.eml, RFC 5322 + MIME) pour l'afficher :
// en-têtes décodés, texte du corps, liste des pièces jointes.
//
// Stdlib uniquement. Le corps affiché est la partie text/plain ; à défaut, le
// HTML réduit à son texte (voir htmlToText). Rien n'est jamais exécuté.
package message

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Limites : un mail hostile ou énorme ne doit ni bloquer ni saturer l'UI.
const (
	MaxText  = 256 << 10 // texte affiché
	maxDepth = 20        // imbrication des multipart
	maxParts = 1000      // nombre total de parties
)

// ErrPartNotFound : la partie demandée n'existe pas.
var ErrPartNotFound = errors.New("partie introuvable dans le message")

// Address est une adresse décodée.
type Address struct {
	Name  string
	Email string
}

// Attachment décrit une pièce jointe. Part est son chemin dans l'arbre MIME
// ("1", "2.1"…), à passer à ExtractPart.
type Attachment struct {
	Part        string
	Filename    string
	ContentType string
	Size        int64 // taille décodée
	Inline      bool  // image intégrée au corps (cid:)
}

// Message est un mail prêt à afficher.
type Message struct {
	Subject     string
	From        []Address
	To          []Address
	Cc          []Address
	ReplyTo     []Address
	Date        time.Time // zéro si absente ou illisible
	Text        string    // corps affichable
	FromHTML    bool      // Text vient d'un corps HTML réduit au texte
	Truncated   bool      // Text a été coupé à MaxText
	Unsupported bool      // jeu de caractères non géré : caractères remplacés
	// Links : liens http(s) du texte (adresses écrites, liens du HTML), triés ;
	// l'UI ne les rend cliquables que si le compte le demande.
	Links       []Link
	Attachments []Attachment
}

var wordDecoder = &mime.WordDecoder{CharsetReader: charsetReader}

// Parse lit un .eml complet.
func Parse(r io.Reader) (*Message, error) {
	m, err := mail.ReadMessage(bufio.NewReader(r))
	if err != nil {
		return nil, fmt.Errorf("message illisible: %w", err)
	}
	msg := &Message{
		Subject: decodeHeader(m.Header.Get("Subject")),
		From:    addresses(m.Header, "From"),
		To:      addresses(m.Header, "To"),
		Cc:      addresses(m.Header, "Cc"),
		ReplyTo: addresses(m.Header, "Reply-To"),
	}
	if d, err := mail.ParseDate(m.Header.Get("Date")); err == nil {
		msg.Date = d
	}

	w := &walker{msg: msg}
	if err := w.entity(textproto.MIMEHeader(m.Header), m.Body, "", 0, ""); err != nil {
		return nil, err
	}
	var anchors []Link
	switch {
	case len(w.plain) > 0:
		msg.Text = tidyBody(strings.Join(w.plain, "\n\n"))
	case len(w.html) > 0:
		msg.Text, anchors = htmlToText(strings.Join(w.html, "\n"))
		msg.FromHTML = true
	}
	if len(msg.Text) > MaxText {
		cut := MaxText
		for cut > 0 && !utf8.RuneStart(msg.Text[cut]) {
			cut--
		}
		msg.Text, msg.Truncated = msg.Text[:cut], true
		anchors = slices.DeleteFunc(anchors, func(l Link) bool { return l.End > cut })
	}
	msg.Links = findLinks(msg.Text, anchors)
	return msg, nil
}

// ExtractPart écrit dans w le contenu décodé de la partie part du .eml r.
func ExtractPart(r io.Reader, part string, w io.Writer) error {
	m, err := mail.ReadMessage(bufio.NewReader(r))
	if err != nil {
		return fmt.Errorf("message illisible: %w", err)
	}
	wk := &walker{target: part, out: w}
	if err := wk.entity(textproto.MIMEHeader(m.Header), m.Body, "", 0, ""); err != nil {
		return err
	}
	if !wk.found {
		return ErrPartNotFound
	}
	return wk.outErr
}

// walker parcourt l'arbre MIME dans un ordre fixe, pour que Parse et
// ExtractPart numérotent les parties de la même façon.
type walker struct {
	msg   *Message
	plain []string
	html  []string
	parts int

	target string    // ExtractPart : partie cherchée
	out    io.Writer // ExtractPart : destination
	found  bool
	outErr error
}

func (w *walker) entity(h textproto.MIMEHeader, body io.Reader, partPath string, depth int, parentType string) error {
	w.parts++
	if w.parts > maxParts || depth > maxDepth {
		return nil // au-delà : ignoré
	}
	mediaType, params := contentType(h, parentType)

	if strings.HasPrefix(mediaType, "multipart/") && params["boundary"] != "" {
		mr := multipart.NewReader(body, params["boundary"])
		for i := 1; ; i++ {
			// NextRawPart : sans décodage automatique du quoted-printable,
			// fait ici pour toutes les parties de la même façon.
			p, err := mr.NextRawPart()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return nil // fin de multipart mal formée : on garde ce qu'on a
			}
			child := strconv.Itoa(i)
			if partPath != "" {
				child = partPath + "." + child
			}
			if err := w.entity(p.Header, p, child, depth+1, mediaType); err != nil {
				return err
			}
			if w.found && w.out != nil {
				return nil
			}
		}
	}

	leafPath := partPath
	if leafPath == "" {
		leafPath = "1" // message sans multipart : une seule partie
	}
	decoded := transferDecoder(h.Get("Content-Transfer-Encoding"), body)

	if w.out != nil { // ExtractPart
		if leafPath == w.target {
			w.found = true
			_, w.outErr = io.Copy(w.out, decoded)
		}
		return nil
	}

	disposition, dparams, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
	filename := decodeHeader(dparams["filename"])
	if filename == "" {
		filename = decodeHeader(params["name"])
	}
	isText := mediaType == "text/plain" || mediaType == "text/html"
	if isText && disposition != "attachment" && filename == "" {
		b, _ := io.ReadAll(io.LimitReader(decoded, MaxText+1)) // erreur de décodage : on garde le début
		if len(b) > MaxText {
			b, w.msg.Truncated = trimPartialRune(b[:MaxText]), true
		}
		s, known := decodeCharset(params["charset"], b)
		if !known {
			w.msg.Unsupported = true
		}
		if mediaType == "text/plain" {
			w.plain = append(w.plain, s)
		} else if len(w.plain) == 0 || parentType != "multipart/alternative" {
			w.html = append(w.html, s)
		}
		return nil
	}

	size, _ := io.Copy(io.Discard, decoded)
	if filename == "" {
		filename = defaultFilename(mediaType, h, leafPath)
	}
	w.msg.Attachments = append(w.msg.Attachments, Attachment{
		Part: leafPath, Filename: safeFilename(filename), ContentType: mediaType, Size: size,
		Inline: disposition == "inline" || (disposition == "" && h.Get("Content-Id") != ""),
	})
	return nil
}

// contentType : type par défaut text/plain, ou message/rfc822 dans un
// multipart/digest (RFC 2046).
func contentType(h textproto.MIMEHeader, parentType string) (string, map[string]string) {
	mediaType, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if mediaType == "" {
		if err != nil && h.Get("Content-Type") != "" {
			return "application/octet-stream", map[string]string{}
		}
		if parentType == "multipart/digest" {
			return "message/rfc822", map[string]string{}
		}
		return "text/plain", map[string]string{}
	}
	if params == nil {
		params = map[string]string{}
	}
	return strings.ToLower(mediaType), params
}

func transferDecoder(encoding string, r io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		// Les retours à la ligne sont ignorés par le décodeur.
		return base64.NewDecoder(base64.StdEncoding, &base64Cleaner{r: r})
	case "quoted-printable":
		return quotedprintable.NewReader(r)
	}
	return r
}

// base64Cleaner retire les caractères hors alphabet base64 (espaces, retours
// à la ligne, tabulations) : beaucoup de mails en contiennent.
type base64Cleaner struct {
	r io.Reader
}

func (c *base64Cleaner) Read(p []byte) (int, error) {
	for {
		n, err := c.r.Read(p)
		j := 0
		for _, b := range p[:n] {
			switch {
			case b >= 'A' && b <= 'Z', b >= 'a' && b <= 'z', b >= '0' && b <= '9', b == '+', b == '/', b == '=':
				p[j] = b
				j++
			}
		}
		if j > 0 || err != nil {
			return j, err
		}
	}
}

func decodeHeader(s string) string {
	if s == "" {
		return ""
	}
	d, err := wordDecoder.DecodeHeader(s)
	if err != nil {
		d = s
	}
	if !utf8.ValidString(d) { // en-tête 8 bits brut, hors RFC 2047
		d, _ = decodeCharset("windows-1252", []byte(d))
	}
	return strings.TrimSpace(d)
}

func addresses(h mail.Header, key string) []Address {
	raw := h.Get(key)
	if raw == "" {
		return nil
	}
	parser := mail.AddressParser{WordDecoder: wordDecoder}
	list, err := parser.ParseList(raw)
	if err != nil {
		// Adresse mal formée : on affiche le texte tel quel.
		return []Address{{Name: decodeHeader(raw)}}
	}
	out := make([]Address, len(list))
	for i, a := range list {
		out[i] = Address{Name: a.Name, Email: a.Address}
	}
	return out
}

func defaultFilename(mediaType string, h textproto.MIMEHeader, partPath string) string {
	if mediaType == "message/rfc822" {
		return "message-" + partPath + ".eml"
	}
	ext := ""
	if exts, _ := mime.ExtensionsByType(mediaType); len(exts) > 0 {
		ext = exts[0]
	}
	return "partie-" + partPath + ext
}

// safeFilename : nom de fichier sans chemin ni caractère de contrôle, pour
// proposer un nom à l'enregistrement.
func safeFilename(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "." || name == ".." || name == "" {
		return "piece-jointe"
	}
	return name
}

// trimPartialRune retire un caractère UTF-8 coupé en fin de b (après une
// troncature), pour ne pas rendre invalide un texte qui l'était.
func trimPartialRune(b []byte) []byte {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				return b[:i]
			}
			break
		}
	}
	return b
}

// tidyBody : fins de ligne unifiées, sans toucher à l'indentation (citations,
// tableaux en texte).
func tidyBody(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.TrimSpace(s)
}
