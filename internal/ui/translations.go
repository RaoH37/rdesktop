package ui

import (
	_ "embed"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/lang"
)

// frTranslations : chaînes de Fyne absentes de sa traduction française
// (texte par défaut d'un widget.Select, sélecteur de fichiers, jours de la
// semaine). Sans elles, Fyne affiche l'anglais et écrit « Translation
// failure » dans la console à chaque création de widget.
//
//go:embed translations/fr.json
var frTranslations []byte

// addTranslations complète les traductions de Fyne ; à appeler avant de
// créer le premier widget. Elles s'ajoutent à celles de Fyne.
func addTranslations() {
	if err := lang.AddTranslationsForLocale(frTranslations, fyne.Locale("fr")); err != nil {
		fyne.LogError("traductions françaises", err)
	}
}
