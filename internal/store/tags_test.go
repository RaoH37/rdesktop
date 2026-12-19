package store

import (
	"context"
	"fmt"
	"testing"
)

func TestReplaceTags(t *testing.T) {
	ctx := context.Background()
	m := openTestMailbox(t)

	if err := m.ReplaceTags(ctx, []Tag{
		{ID: "64", Name: []byte("n64"), Color: []byte("c64"), Count: 3},
		{ID: "65", Name: []byte("n65"), Color: []byte("c65")},
	}); err != nil {
		t.Fatal(err)
	}
	// 65 disparaît, 64 change, 66 arrive.
	if err := m.ReplaceTags(ctx, []Tag{
		{ID: "64", Name: []byte("x64"), Color: []byte("c64"), Unread: 1, Count: 4},
		{ID: "66", Name: []byte("n66"), Color: []byte("c66")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.UpsertTag(ctx, Tag{ID: "67", Name: []byte("n67"), Color: []byte("")}); err != nil {
		t.Fatal(err)
	}
	tags, err := m.ListTags(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 3 || tags[0].ID != "64" || string(tags[0].Name) != "x64" ||
		tags[0].Unread != 1 || tags[0].Count != 4 || tags[1].ID != "66" || tags[2].ID != "67" {
		t.Fatalf("tags = %+v", tags)
	}
}

// Modification et suppression locales : appliquées tout de suite, mises en
// file, et protégées de la lecture tant qu'elles ne sont pas envoyées.
func TestQueueTagActions(t *testing.T) {
	ctx := context.Background()
	m := openTestMailbox(t)
	server := []Tag{
		{ID: "64", Name: []byte("n64"), Color: []byte("c64")},
		{ID: "65", Name: []byte("n65"), Color: []byte("c65")},
	}
	if err := m.ReplaceTags(ctx, server); err != nil {
		t.Fatal(err)
	}

	if ok, err := m.QueueTagUpdate(ctx, "64", []byte("x64"), nil, 1); !ok || err != nil {
		t.Fatalf("renommage : %v %v", ok, err)
	}
	if ok, err := m.QueueTagUpdate(ctx, "64", []byte("y64"), []byte("d64"), 2); !ok || err != nil {
		t.Fatalf("modification : %v %v", ok, err)
	}
	if ok, _ := m.QueueTagUpdate(ctx, "99", []byte("x"), nil, 3); ok {
		t.Fatal("tag absent modifié")
	}
	if ok, err := m.QueueTagDelete(ctx, "65", 4); !ok || err != nil {
		t.Fatalf("suppression : %v %v", ok, err)
	}

	// La lecture ne défait rien.
	if err := m.ReplaceTags(ctx, server); err != nil {
		t.Fatal(err)
	}
	tags, _ := m.ListTags(ctx)
	if len(tags) != 1 || string(tags[0].Name) != "y64" || string(tags[0].Color) != "d64" {
		t.Fatalf("tags = %+v", tags)
	}

	actions, err := m.PendingActions(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range actions {
		got = append(got, a.Entity+" "+a.ItemID+" "+a.Op)
	}
	want := []string{"tag 64 rename", "tag 64 color", "tag 65 delete"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("file = %q", got)
	}

	// Une fois envoyées, le serveur fait foi.
	for _, a := range actions {
		m.DeleteAction(ctx, a.ID)
	}
	if err := m.ReplaceTags(ctx, server); err != nil {
		t.Fatal(err)
	}
	tags, _ = m.ListTags(ctx)
	if len(tags) != 2 || string(tags[0].Name) != "n64" {
		t.Fatalf("tags = %+v", tags)
	}
}
