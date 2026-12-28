package ui

import (
	"encoding/json"
	"testing"
)

func TestFrTranslations(t *testing.T) {
	var m map[string]string
	if err := json.Unmarshal(frTranslations, &m); err != nil {
		t.Fatalf("fr.json : %v", err)
	}
	if m["(Select one)"] == "" {
		t.Fatal("texte par défaut de widget.Select absent")
	}
	addTranslations() // ne doit pas échouer
}
