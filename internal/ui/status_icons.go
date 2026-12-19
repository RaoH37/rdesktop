package ui

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"

	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// Icônes d'état d'un message dans la liste, à gauche de la date.

// messageStatus : un état affiché par une icône.
type messageStatus int

const (
	statusUrgent messageStatus = iota
	statusFlagged
	statusAttachment
	statusReplied
	statusForwarded
	statusLowPriority
	statusCount
)

// messageStatuses : états d'un message, dans l'ordre d'affichage.
func messageStatuses(h appsync.Header) []messageStatus {
	var out []messageStatus
	for s, on := range [statusCount]bool{
		statusUrgent:      h.Urgent(),
		statusFlagged:     h.Flagged(),
		statusAttachment:  h.HasAttachment(),
		statusReplied:     h.Replied(),
		statusForwarded:   h.Forwarded(),
		statusLowPriority: h.LowPriority(),
	} {
		if on {
			out = append(out, messageStatus(s))
		}
	}
	return out
}

// icon : icône de l'état. Important en rouge, suivi en orange (couleur
// principale du thème), le reste en couleur discrète pour ne pas charger
// la liste.
func (s messageStatus) icon() fyne.Resource {
	switch s {
	case statusUrgent:
		return theme.NewColoredResource(theme.ErrorIcon(), theme.ColorNameError)
	case statusFlagged:
		return theme.NewColoredResource(flagIcon, theme.ColorNamePrimary)
	case statusAttachment:
		return theme.NewColoredResource(theme.MailAttachmentIcon(), theme.ColorNamePlaceHolder)
	case statusReplied:
		return theme.NewColoredResource(theme.MailReplyIcon(), theme.ColorNamePlaceHolder)
	case statusForwarded:
		return theme.NewColoredResource(theme.MailForwardIcon(), theme.ColorNamePlaceHolder)
	case statusLowPriority:
		return theme.NewColoredResource(theme.MoveDownIcon(), theme.ColorNamePlaceHolder)
	}
	return nil
}

// flagIcon : drapeau (Fyne n'en a pas). Tracé de l'icône « flag » de
// Material Design (Google, licence Apache 2.0), comme les icônes de Fyne.
var flagIcon = theme.NewThemedResource(fyne.NewStaticResource("flag.svg", []byte(
	`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">`+
		`<path fill="#000000" d="M14.4 6L14 4H5v17h2v-7h5.6l.4 2h7V6z"/></svg>`)))
