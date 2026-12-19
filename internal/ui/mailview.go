package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/RaoH37/rdesktop/internal/message"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// Logique de présentation des mails, sans Fyne (testée dans mailview_test.go).

// systemFolders : nom affiché et rang des dossiers système (ID fixes).
var systemFolders = map[string]struct {
	name string
	rank int
}{
	"2": {"Réception", 0},
	"6": {"Brouillons", 1},
	"5": {"Envoyés", 2},
	"4": {"Spam", 3},
	"3": {"Corbeille", 4},
}

// folderTree indexe les dossiers pour widget.Tree : "" est la racine.
type folderTree struct {
	byID     map[string]appsync.Folder
	children map[string][]string
}

func newFolderTree(folders []appsync.Folder) folderTree {
	t := folderTree{byID: map[string]appsync.Folder{}, children: map[string][]string{}}
	for _, f := range folders {
		t.byID[f.ID] = f
	}
	for _, f := range folders {
		parent := f.ParentID
		if _, ok := t.byID[parent]; !ok {
			parent = "" // racine du compte (ID 1) ou parent non synchronisé
		}
		t.children[parent] = append(t.children[parent], f.ID)
	}
	for _, ids := range t.children {
		sort.Slice(ids, func(i, j int) bool { return t.less(ids[i], ids[j]) })
	}
	return t
}

// less : dossiers système d'abord dans l'ordre habituel, puis par nom.
func (t folderTree) less(a, b string) bool {
	sa, okA := systemFolders[a]
	sb, okB := systemFolders[b]
	switch {
	case okA && okB:
		return sa.rank < sb.rank
	case okA != okB:
		return okA
	}
	na, nb := strings.ToLower(t.byID[a].Name), strings.ToLower(t.byID[b].Name)
	if na != nb {
		return na < nb
	}
	return a < b
}

// label : nom affiché, suivi du nombre de non lus.
func (t folderTree) label(id string) string {
	f := t.byID[id]
	name := f.Name
	if s, ok := systemFolders[id]; ok {
		name = s.name
	}
	if f.Unread > 0 {
		return fmt.Sprintf("%s (%d)", name, f.Unread)
	}
	return name
}

var shortMonths = [...]string{"janv.", "févr.", "mars", "avr.", "mai", "juin",
	"juil.", "août", "sept.", "oct.", "nov.", "déc."}

// listDate : heure pour aujourd'hui, jour et mois pour l'année en cours,
// date complète sinon.
func listDate(d, now time.Time) string {
	d = d.In(now.Location())
	switch {
	case d.Year() == now.Year() && d.YearDay() == now.YearDay():
		return d.Format("15:04")
	case d.Year() == now.Year():
		return fmt.Sprintf("%d %s", d.Day(), shortMonths[d.Month()-1])
	default:
		return d.Format("02/01/2006")
	}
}

// fullDate : date complète pour l'aperçu.
func fullDate(d time.Time) string {
	return fmt.Sprintf("%d %s %d à %s", d.Day(), shortMonths[d.Month()-1], d.Year(), d.Format("15:04"))
}

// displayAddress : nom s'il existe, sinon l'adresse.
func displayAddress(a appsync.Address) string {
	if a.Name != "" {
		return a.Name
	}
	if a.Email != "" {
		return a.Email
	}
	return "(inconnu)"
}

// fullAddress : "Nom <adresse>" ou l'adresse seule.
func fullAddress(a appsync.Address) string {
	if a.Name != "" && a.Email != "" {
		return a.Name + " <" + a.Email + ">"
	}
	return displayAddress(a)
}

func addressList(as []appsync.Address) string {
	parts := make([]string, len(as))
	for i, a := range as {
		parts[i] = fullAddress(a)
	}
	return strings.Join(parts, ", ")
}

// listCorrespondent : dans Envoyés et Brouillons on affiche le destinataire.
func listCorrespondent(h appsync.Header) string {
	if (h.FolderID == "5" || h.FolderID == "6") && len(h.To) > 0 {
		return "À : " + displayAddress(h.To[0])
	}
	return displayAddress(h.From)
}

// listSubject : objet, avec un repère pour les pièces jointes et le suivi.
func listSubject(h appsync.Header) string {
	s := h.Subject
	if s == "" {
		s = "(sans objet)"
	}
	if h.HasAttachment() {
		s = "📎 " + s
	}
	if h.Flagged() {
		s = "⚑ " + s
	}
	return s
}

// syncStatusText : texte de la ligne d'état.
func syncStatusText(st appsync.Status, errText string) string {
	last := ""
	if !st.LastSync.IsZero() {
		last = " (dernière synchro à " + st.LastSync.Format("15:04") + ")"
	}
	pending := ""
	if n := st.Result.Pending; n > 0 {
		pending = fmt.Sprintf(" — %d modification(s) en attente d'envoi", n)
	}
	switch {
	case st.Running:
		return "⟳ Synchronisation…"
	case st.Err != nil:
		return "○ Hors ligne : " + errText + last + pending
	default:
		s := "● À jour à " + st.LastSync.Format("15:04") + pending
		if n := st.Result.BodyErrors; n > 0 {
			s += fmt.Sprintf(" — %d contenu(s) non téléchargé(s), nouvel essai plus tard", n)
		}
		return s
	}
}

// rejectedText : message après des actions refusées par le serveur.
func rejectedText(n int) string {
	if n == 1 {
		return "Le serveur a refusé une modification (message ou dossier introuvable, droits…).\n" +
			"Elle a été annulée : l'état du serveur est rétabli."
	}
	return fmt.Sprintf("Le serveur a refusé %d modifications (message ou dossier introuvable, droits…).\n"+
		"Elles ont été annulées : l'état du serveur est rétabli.", n)
}

// folderChoice est un dossier proposé comme destination d'un déplacement.
type folderChoice struct {
	ID    string
	Label string // nom indenté selon la profondeur
}

// moveTargets : dossiers où déplacer un message de exclude, dans l'ordre de
// l'arborescence affichée.
func moveTargets(t folderTree, exclude string) []folderChoice {
	var out []folderChoice
	var walk func(parent string, depth int)
	walk = func(parent string, depth int) {
		for _, id := range t.children[parent] {
			if id != exclude {
				name := t.byID[id].Name
				if s, ok := systemFolders[id]; ok {
					name = s.name
				}
				out = append(out, folderChoice{ID: id, Label: strings.Repeat("    ", depth) + name})
			}
			walk(id, depth+1)
		}
	}
	walk("", 0)
	return out
}

// readerNotice : avertissements sur l'affichage d'un message, "" s'il n'y en a pas.
func readerNotice(m *message.Message) string {
	var parts []string
	if m.FromHTML {
		parts = append(parts, "Message HTML affiché en texte simple (images et mise en forme non chargées)")
	}
	if m.Truncated {
		parts = append(parts, "message trop long, seul le début est affiché")
	}
	if m.Unsupported {
		parts = append(parts, "jeu de caractères non géré, certains caractères peuvent être mal affichés")
	}
	if len(parts) == 0 {
		return ""
	}
	return capitalize(strings.Join(parts, " ; ")) + "."
}

// humanSize : taille lisible, en unités françaises.
func humanSize(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d o", n)
	case n < 1000*1000:
		return fmt.Sprintf("%d Ko", (n+500)/1000)
	case n < 1000*1000*1000:
		return strings.Replace(fmt.Sprintf("%.1f Mo", float64(n)/1e6), ".", ",", 1)
	default:
		return strings.Replace(fmt.Sprintf("%.1f Go", float64(n)/1e9), ".", ",", 1)
	}
}

// attachmentLabel : "📎 nom — taille", avec la mention des images intégrées.
func attachmentLabel(a message.Attachment) string {
	s := "📎 " + a.Filename + " — " + humanSize(a.Size)
	if a.Inline {
		s += " (intégrée au message)"
	}
	return s
}
