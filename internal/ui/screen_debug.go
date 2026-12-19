package ui

import (
	"context"
	"net/url"
	"path/filepath"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/widget"
)

// debugWarning : affiché avant d'activer le mode debug.
const debugWarning = "Le mode debug aide votre administrateur à diagnostiquer un problème.\n\n" +
	"Tant qu'il est actif, les échanges avec le serveur sont enregistrés EN CLAIR\n" +
	"dans un fichier de trace : adresses, objets et extraits de vos messages\n" +
	"(les mots de passe et jetons de connexion sont masqués).\n\n" +
	"Ne transmettez ce fichier qu'à une personne de confiance.\n" +
	"Il est effacé quand vous désactivez le mode debug."

// showDiagnostic : mode debug du compte et emplacement des fichiers à
// transmettre à l'administrateur.
func (h *homeScreen) showDiagnostic() {
	c, sess := h.c, h.sess
	logPath, tracePath := sess.LogPath(), sess.TracePath()

	pathLabel := func(p string) *widget.Label {
		l := widget.NewLabel(p)
		l.Selectable = true // copier le chemin
		return l
	}
	openDir := func(dir string) {
		u, err := url.Parse(storage.NewFileURI(dir).String())
		if err == nil {
			err = c.app.OpenURL(u)
		}
		if err != nil {
			dialog.ShowInformation("Diagnostic", userMessage(err), c.win)
		}
	}

	traceRow := container.NewVBox(
		widget.NewLabelWithStyle("Trace des échanges avec le serveur (contient des données personnelles)",
			fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		container.NewBorder(nil, nil, nil,
			widget.NewButton("Ouvrir le dossier", func() { openDir(filepath.Dir(tracePath)) }),
			pathLabel(tracePath)))
	setTraceVisible := func(on bool) {
		if on {
			traceRow.Show()
		} else {
			traceRow.Hide()
		}
	}

	var check *widget.Check
	check = widget.NewCheck("Mode debug pour ce compte", func(on bool) {
		if on == sess.Debug() {
			return
		}
		apply := func() {
			background(10*time.Second,
				func(ctx context.Context) (struct{}, error) { return struct{}{}, sess.SetDebug(ctx, on) },
				func(_ struct{}, err error) {
					if err != nil {
						dialog.ShowInformation("Mode debug", userMessage(err), c.win)
					}
					check.SetChecked(sess.Debug())
					setTraceVisible(sess.Debug())
					h.showDebugBanner()
				})
		}
		if !on {
			apply()
			return
		}
		dialog.ShowConfirm("Activer le mode debug ?", debugWarning, func(ok bool) {
			if ok {
				apply()
			} else {
				check.SetChecked(false)
			}
		}, c.win)
	})
	check.SetChecked(sess.Debug())
	setTraceVisible(sess.Debug())

	content := container.NewVBox(
		check,
		widget.NewSeparator(),
		widget.NewLabelWithStyle("Journal de l'application (sans données personnelles)", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		container.NewBorder(nil, nil, nil,
			widget.NewButton("Ouvrir le dossier", func() { openDir(filepath.Dir(logPath)) }),
			pathLabel(logPath)),
		traceRow,
	)
	d := dialog.NewCustom("Diagnostic", "Fermer", content, c.win)
	d.Resize(fyne.NewSize(720, 0))
	d.Show()
}

// showDebugBanner affiche le bandeau « mode debug » tant qu'il est actif.
func (h *homeScreen) showDebugBanner() {
	if h.sess.Debug() {
		h.debugBanner.Show()
	} else {
		h.debugBanner.Hide()
	}
	h.top.Refresh()
}

func newDebugBanner() *widget.Label {
	l := widget.NewLabelWithStyle("Mode debug actif : les échanges avec le serveur sont enregistrés (Fichier > Diagnostic…).",
		fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	l.Importance = widget.WarningImportance
	l.Truncation = fyne.TextTruncateEllipsis
	return l
}
