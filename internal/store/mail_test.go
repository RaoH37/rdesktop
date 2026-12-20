package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

func openTestMailbox(t *testing.T) *Mailbox {
	t.Helper()
	m, err := OpenMailbox(filepath.Join(t.TempDir(), "account.db"), testKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	return m
}

func TestReplaceFolders(t *testing.T) {
	ctx := context.Background()
	m := openTestMailbox(t)

	if _, err := m.ReplaceFolders(ctx, []Folder{
		{ID: "2", ParentID: "1", Name: "n2", ServerModSeq: 10},
		{ID: "257", ParentID: "1", Name: "n257", ServerModSeq: 20},
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetFolderSynced(ctx, "2", 10); err != nil {
		t.Fatal(err)
	}
	if err := m.UpsertMessages(ctx, []Message{
		{ID: "100", FolderID: "2", Date: 1},
		{ID: "101", FolderID: "257", Date: 2},
	}); err != nil {
		t.Fatal(err)
	}

	// 257 disparaît ; 2 change, sans perdre synced_modseq.
	removed, err := m.ReplaceFolders(ctx, []Folder{
		{ID: "2", ParentID: "1", Name: "n2bis", ServerModSeq: 11, Count: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(removed, []string{"101"}) {
		t.Fatalf("supprimés = %v", removed)
	}
	fs, err := m.ListFolders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 1 || string(fs[0].Name) != "n2bis" || fs[0].ServerModSeq != 11 || fs[0].SyncedModSeq != 10 || fs[0].Count != 1 {
		t.Fatalf("dossiers = %+v", fs)
	}
	if _, err := m.GetMessage(ctx, "101"); err != ErrNotFound {
		t.Fatalf("message 101 : %v", err)
	}
}

func TestMessages(t *testing.T) {
	ctx := context.Background()
	m := openTestMailbox(t)

	msgs := []Message{
		{ID: "1", FolderID: "2", Date: 100, Rev: 1, Subject: "a"},
		{ID: "2", FolderID: "2", Date: 300, Rev: 1},
		{ID: "3", FolderID: "2", Date: 200, Rev: 1},
		{ID: "4", FolderID: "5", Date: 400, Rev: 1},
	}
	if err := m.UpsertMessages(ctx, msgs); err != nil {
		t.Fatal(err)
	}
	list, err := m.ListMessages(ctx, "2")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, x := range list {
		ids = append(ids, x.ID)
	}
	if !slices.Equal(ids, []string{"2", "3", "1"}) {
		t.Fatalf("ordre = %v", ids)
	}

	// Contenu manquant depuis la date 200 : 4, 2, 3.
	refs, err := m.MessagesWithoutBody(ctx, 200, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 3 || refs[0].ID != "4" {
		t.Fatalf("sans contenu = %v", refs)
	}
	if err := m.SetBodyRev(ctx, "4", 1); err != nil {
		t.Fatal(err)
	}
	// Un déplacement (mise à jour) garde le contenu.
	msgs[3].FolderID = "2"
	if err := m.UpsertMessages(ctx, msgs[3:]); err != nil {
		t.Fatal(err)
	}
	x, err := m.GetMessage(ctx, "4")
	if err != nil {
		t.Fatal(err)
	}
	if !x.HasBody() || x.FolderID != "2" {
		t.Fatalf("message 4 = %+v", x)
	}
	// Une nouvelle révision invalide le contenu.
	msgs[3].Rev = 2
	if err := m.UpsertMessages(ctx, msgs[3:]); err != nil {
		t.Fatal(err)
	}
	if x, _ := m.GetMessage(ctx, "4"); x.HasBody() {
		t.Fatal("le contenu d'une ancienne révision compte encore")
	}
	if n, _ := m.CountMessages(ctx, "2"); n != 4 {
		t.Fatalf("nombre = %d", n)
	}
	if _, err := m.DeleteMessages(ctx, []string{"1", "4"}); err != nil {
		t.Fatal(err)
	}
	got, _ := m.FolderMessageIDs(ctx, "2")
	slices.Sort(got)
	if !slices.Equal(got, []string{"2", "3"}) {
		t.Fatalf("restants = %v", got)
	}
}

func TestListTaggedMessages(t *testing.T) {
	ctx := context.Background()
	m := openTestMailbox(t)
	if err := m.UpsertMessages(ctx, []Message{
		{ID: "100", FolderID: "2", Date: 1, Tags: "64"},
		{ID: "101", FolderID: "257", Date: 3, Tags: "65,64"},
		{ID: "102", FolderID: "2", Date: 2, Tags: "640"}, // autre tag : 64 ne doit pas le trouver
		{ID: "103", FolderID: TrashFolderID, Date: 4, Tags: "64"},
		{ID: "104", FolderID: "2", Date: 5},
	}); err != nil {
		t.Fatal(err)
	}
	ids := func(ms []Message, err error) []string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range ms {
			out = append(out, x.ID)
		}
		return out
	}
	if got := ids(m.ListTaggedMessages(ctx, "64", TrashFolderID, SpamFolderID)); !slices.Equal(got, []string{"101", "100"}) {
		t.Fatalf("tag 64 = %v", got)
	}
	if got := ids(m.ListTaggedMessages(ctx, "64")); !slices.Equal(got, []string{"103", "101", "100"}) {
		t.Fatalf("tag 64 avec corbeille = %v", got)
	}
	if got := ids(m.ListTaggedMessages(ctx, "6%")); len(got) != 0 {
		t.Fatalf("joker LIKE interprété : %v", got)
	}
}

func TestMessageCc(t *testing.T) {
	ctx := context.Background()
	m := openTestMailbox(t)
	msgs := []Message{{ID: "1", FolderID: "2", Date: 100, Rev: 1}, {ID: "2", FolderID: "2", Date: 200, Rev: 1}}
	if err := m.UpsertMessages(ctx, msgs); err != nil {
		t.Fatal(err)
	}
	todo := func() []string {
		t.Helper()
		refs, err := m.MessagesWithoutCc(ctx, 10)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range refs {
			ids = append(ids, r.ID)
		}
		return ids
	}
	cc := func(id string) *string {
		t.Helper()
		x, err := m.GetMessage(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return x.Cc
	}
	str := func(p *string) string {
		if p == nil {
			return "<nil>"
		}
		return *p
	}
	if ids := todo(); len(ids) != 0 {
		t.Fatalf("sans .eml : %v", ids)
	}
	m.SetBodyRev(ctx, "1", 1)
	m.SetBodyRev(ctx, "2", 1)
	if ids := todo(); !slices.Equal(ids, []string{"2", "1"}) {
		t.Fatalf("à lire : %v", ids)
	}
	if err := m.SetCc(ctx, "1", 1, "cc"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetCc(ctx, "2", 1, ""); err != nil { // lu, sans Cc
		t.Fatal(err)
	}
	if ids := todo(); len(ids) != 0 || str(cc("1")) != "cc" || cc("2") == nil {
		t.Fatalf("après lecture : %v, %q, %v", ids, str(cc("1")), cc("2"))
	}
	if err := m.SetCc(ctx, "1", 7, "autre"); err != nil || str(cc("1")) != "cc" {
		t.Fatalf("autre révision : %q, %v", str(cc("1")), err)
	}
	// Même révision (drapeaux changés) : Cc gardés ; nouvelle révision : à relire.
	msgs[0].Flags, msgs[1].Rev = "u", 2
	if err := m.UpsertMessages(ctx, msgs); err != nil {
		t.Fatal(err)
	}
	if str(cc("1")) != "cc" || cc("2") != nil {
		t.Fatalf("après mise à jour : %q, %v", str(cc("1")), cc("2"))
	}
}

// TestSearchMessages : index plein texte (accents, casse, préfixes, colonnes,
// valeurs JSON seulement, mises à jour) et filtres en clair.
func TestSearchMessages(t *testing.T) {
	ctx := context.Background()
	m := openTestMailbox(t)
	msgs := []Message{
		{ID: "1", FolderID: "2", Date: 100, Flags: "u", Tags: "64,65", Subject: "Réunion d'équipe",
			Sender: `{"n":"Alice","e":"alice@example.test"}`, Recipients: `{"to":[{"e":"bob@example.test"}]}`},
		{ID: "2", FolderID: "5", Date: 200, Flags: "fa", Subject: "Facture",
			Sender: `{"e":"bob@example.test"}`, Fragment: "réunion reportée"},
		{ID: "3", FolderID: "3", Date: 300, Subject: "reunion",
			Sender: `{"e":"carol@example.test"}`},
	}
	if err := m.UpsertMessages(ctx, msgs); err != nil {
		t.Fatal(err)
	}
	ids := func(q MessageQuery) []string {
		t.Helper()
		got, err := m.SearchMessages(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, x := range got {
			ids = append(ids, x.ID)
		}
		return ids
	}
	for _, tc := range []struct {
		q    MessageQuery
		want []string
	}{
		{MessageQuery{}, []string{"3", "2", "1"}},
		{MessageQuery{Match: `"REUNION"`}, []string{"3", "2", "1"}},
		{MessageQuery{Match: `"reu"*`}, []string{"3", "2", "1"}},
		{MessageQuery{Match: `{subject}: "réunion"`}, []string{"3", "1"}},
		{MessageQuery{Match: `{sender}: "bob"*`}, []string{"2"}},
		{MessageQuery{Match: `{recipients}: "bob"*`}, []string{"1"}},
		{MessageQuery{Match: `"e"`}, nil}, // clé JSON, pas indexée
		{MessageQuery{Match: `"reunion"`, ExceptFolders: []string{"3"}}, []string{"2", "1"}},
		{MessageQuery{InFolders: []string{"2", "5"}}, []string{"2", "1"}},
		{MessageQuery{InFolders: []string{}}, nil},
		{MessageQuery{TagID: "65"}, []string{"1"}},
		{MessageQuery{TagID: "6"}, nil},
		{MessageQuery{After: 200}, []string{"3", "2"}},
		{MessageQuery{Before: 200}, []string{"1"}},
		{MessageQuery{Unread: true}, []string{"1"}},
		{MessageQuery{Flagged: true, WithAttachment: true}, []string{"2"}},
	} {
		if got := ids(tc.q); !slices.Equal(got, tc.want) {
			t.Errorf("%+v : %v, attendu %v", tc.q, got, tc.want)
		}
	}

	// Cc lus dans le .eml : indexés avec les destinataires.
	m.SetCc(ctx, "3", 0, `[{"n":"Dédé","e":"dede@example.test"}]`)
	if got := ids(MessageQuery{Match: `{recipients}: "dede"`}); !slices.Equal(got, []string{"3"}) {
		t.Errorf("Cc : %v", got)
	}
	// Objet modifié, message supprimé : l'index suit.
	msgs[0].Subject, msgs[0].Rev = "Autre chose", 1
	if err := m.UpsertMessages(ctx, msgs[:1]); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DeleteMessages(ctx, []string{"3"}); err != nil {
		t.Fatal(err)
	}
	if got := ids(MessageQuery{Match: `"reunion"`}); !slices.Equal(got, []string{"2"}) {
		t.Errorf("après modification : %v", got)
	}
}
