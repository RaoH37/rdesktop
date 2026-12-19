package store

import (
	"context"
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
