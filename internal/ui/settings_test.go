package ui

import (
	"context"
	"slices"
	"testing"

	"fyne.io/fyne/v2/theme"

	"github.com/RaoH37/rdesktop/internal/account"
)

func TestUISettingsNormalize(t *testing.T) {
	got := uiSettings{Theme: "violet", Font: "Ubuntu", TextSize: 99}.normalize()
	if got != (uiSettings{Theme: themeDark, Font: "Ubuntu", TextSize: defaultTextSize}) {
		t.Fatalf("normalize = %+v", got)
	}
	if got := defaultUISettings(); got.Theme != themeDark || got.Font != fontSystem || got.TextSize != 15 {
		t.Fatalf("défaut = %+v", got)
	}
}

func TestUISettingsSaved(t *testing.T) {
	svc, err := account.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	ctx := context.Background()
	if got := loadUISettings(ctx, svc); got != defaultUISettings() {
		t.Fatalf("sans préférence : %+v", got)
	}
	want := uiSettings{Theme: themeContrast, Font: fontBuiltin, TextSize: 18}
	if err := saveUISettings(ctx, svc, want); err != nil {
		t.Fatal(err)
	}
	if got := loadUISettings(ctx, svc); got != want {
		t.Fatalf("relu : %+v", got)
	}
}

func TestThemePalettes(t *testing.T) {
	for id, p := range palettes {
		th := newAppTheme(uiSettings{Theme: id, Font: fontBuiltin, TextSize: 17})
		if th.Color(theme.ColorNameBackground, theme.VariantDark) != p.background ||
			th.Color(theme.ColorNameForeground, theme.VariantDark) != p.foreground {
			t.Errorf("%s : couleurs", id)
		}
		if th.Size(theme.SizeNameText) != 17 {
			t.Errorf("%s : taille %v", id, th.Size(theme.SizeNameText))
		}
		if th.regular != nil {
			t.Errorf("%s : police intégrée attendue", id)
		}
	}
}

func TestParseFontList(t *testing.T) {
	out := "Ubuntu|/usr/share/fonts/Ubuntu-R.ttf\n" +
		"DejaVu Sans|/usr/share/fonts/DejaVuSans.ttf\n" +
		"ubuntu|/x/u.otf\n" +
		"Ubuntu|/usr/share/fonts/Ubuntu-B.ttf\n" + // doublon
		"Noto Sans CJK|/usr/share/fonts/NotoSansCJK.ttc\n" + // collection : inutilisable
		"Nimbus|/usr/share/fonts/n.pfb\n" +
		"|/sans/famille.ttf\n" +
		"ligne cassée\n"
	if got := parseFontList(out); !slices.Equal(got, []string{"DejaVu Sans", "Ubuntu", "ubuntu"}) {
		t.Fatalf("familles = %q", got)
	}
}

func TestFontChoices(t *testing.T) {
	fams := []string{"DejaVu Sans", "Ubuntu", "Ubuntu Mono"}
	all := fontChoices(fams, "")
	if len(all) != 5 || all[0].value != fontSystem || all[1].value != fontBuiltin || all[2].value != "DejaVu Sans" {
		t.Fatalf("tout = %+v", all)
	}
	got := fontChoices(fams, " ubu ")
	if len(got) != 2 || got[0].value != "Ubuntu" || got[1].value != "Ubuntu Mono" {
		t.Fatalf("filtre = %+v", got)
	}
}
