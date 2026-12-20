package account

import (
	"context"
	"slices"
	"testing"
	"time"

	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

func sortIDs(hs []appsync.Header) []string {
	ids := make([]string, len(hs))
	for i, h := range hs {
		ids[i] = h.ID
	}
	return ids
}

func TestSortHeaders(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 12, d, 10, 0, 0, 0, time.UTC) }
	me := appsync.Address{Email: "Alice@Example.test"} // casse différente du compte
	other := appsync.Address{Email: "bob@example.test"}
	base := []appsync.Header{
		{ID: "1", Date: day(1), To: []appsync.Address{other}},
		{ID: "2", Date: day(2), Flags: "u", Cc: []appsync.Address{me}},
		{ID: "3", Date: day(3), To: []appsync.Address{other, me}},
		{ID: "4", Date: day(4), Flags: "u", To: []appsync.Address{other}},
		{ID: "5", Date: day(5), Cc: []appsync.Address{me}},
		{ID: "6", Date: day(6), To: []appsync.Address{me}, Cc: []appsync.Address{me}},
	}
	for _, tc := range []struct {
		name string
		f    FolderSort
		want []string
	}{
		{"défaut", FolderSort{}, []string{"6", "5", "4", "3", "2", "1"}},
		{"plus anciens", FolderSort{Ascending: true}, []string{"1", "2", "3", "4", "5", "6"}},
		{"non lus", FolderSort{UnreadFirst: true}, []string{"4", "2", "6", "5", "3", "1"}},
		{"À", FolderSort{ToMeFirst: true}, []string{"6", "3", "5", "4", "2", "1"}},
		{"tout, plus anciens", FolderSort{Ascending: true, UnreadFirst: true, ToMeFirst: true},
			[]string{"2", "4", "3", "6", "1", "5"}},
	} {
		hs := slices.Clone(base)
		SortHeaders(hs, tc.f, "alice@example.test")
		if got := sortIDs(hs); !slices.Equal(got, tc.want) {
			t.Errorf("%s : %v, attendu %v", tc.name, got, tc.want)
		}
	}
}

func TestFolderSortPref(t *testing.T) {
	// Ancienne valeur « cc » (option retirée) : ignorée.
	if got := parseFolderSort("asc,cc,to"); got != (FolderSort{Ascending: true, ToMeFirst: true}) {
		t.Errorf("« cc » : %+v", got)
	}
	for _, f := range []FolderSort{{}, {Ascending: true}, {UnreadFirst: true},
		{Ascending: true, UnreadFirst: true, ToMeFirst: true}} {
		if got := parseFolderSort(f.String()); got != f {
			t.Errorf("%+v → %q → %+v", f, f.String(), got)
		}
	}
	s, _ := newService(t)
	sess := create(t, s, alice)
	ctx := context.Background()
	if f, err := sess.FolderSort(ctx, "2"); err != nil || f != (FolderSort{}) {
		t.Fatalf("défaut : %+v, %v", f, err)
	}
	want := FolderSort{Ascending: true, ToMeFirst: true}
	if err := sess.SetFolderSort(ctx, "2", want); err != nil {
		t.Fatal(err)
	}
	if f, _ := sess.FolderSort(ctx, "2"); f != want {
		t.Fatalf("relu : %+v", f)
	}
	if f, _ := sess.FolderSort(ctx, "5"); f != (FolderSort{}) {
		t.Fatalf("autre dossier : %+v", f)
	}
	if err := sess.SetFolderSort(ctx, "", want); err == nil {
		t.Fatal("dossier vide accepté")
	}
}
