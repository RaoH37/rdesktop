package store

import (
	"context"
	"maps"
	"slices"
	"testing"
)

func queueFixture(t *testing.T) (*Mailbox, context.Context) {
	t.Helper()
	ctx := context.Background()
	m := openTestMailbox(t)
	if _, err := m.ReplaceFolders(ctx, []Folder{
		{ID: "2", Name: []byte("n"), Count: 2, Unread: 1, ServerModSeq: 5},
		{ID: "3", Name: []byte("n"), ServerModSeq: 5},
		{ID: "257", Name: []byte("n"), ServerModSeq: 5},
	}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"2", "3", "257"} {
		if err := m.SetFolderSynced(ctx, id, 5); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.UpsertMessages(ctx, []Message{
		{ID: "100", FolderID: "2", Date: 1, Flags: "u"},
		{ID: "101", FolderID: "2", Date: 2, Flags: "a"},
	}); err != nil {
		t.Fatal(err)
	}
	return m, ctx
}

func folderState(t *testing.T, m *Mailbox) map[string][3]int {
	t.Helper()
	fs, err := m.ListFolders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][3]int{}
	for _, f := range fs {
		out[f.ID] = [3]int{f.Count, f.Unread, f.SyncedModSeq}
	}
	return out
}

func TestQueueMessageActionLocalEffect(t *testing.T) {
	m, ctx := queueFixture(t)

	// Déjà lu : ignoré, rien dans la file.
	changed, err := m.QueueMessageAction(ctx, OpRead, []string{"101", "999"}, "", 1)
	if err != nil || len(changed) != 0 {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	if changed, err = m.QueueMessageAction(ctx, OpRead, []string{"100"}, "", 1); err != nil || !slices.Equal(changed, []string{"100"}) {
		t.Fatalf("changed = %v, err = %v", changed, err)
	}
	if _, err := m.QueueMessageAction(ctx, OpFlag, []string{"101"}, "", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := m.QueueMessageAction(ctx, OpUnread, []string{"101"}, "", 3); err != nil {
		t.Fatal(err)
	}
	if _, err := m.QueueMessageAction(ctx, OpMove, []string{"101"}, "257", 4); err != nil {
		t.Fatal(err)
	}
	if _, err := m.QueueMessageAction(ctx, OpTrash, []string{"100"}, "", 5); err != nil {
		t.Fatal(err)
	}

	m100, _ := m.GetMessage(ctx, "100")
	m101, _ := m.GetMessage(ctx, "101")
	if m100.FolderID != "3" || m100.Flags != "" || m101.FolderID != "257" || m101.Flags != "afu" {
		t.Fatalf("messages : %+v / %+v", m100, m101)
	}
	want := map[string][3]int{"2": {0, 0, 5}, "3": {1, 0, 5}, "257": {1, 1, 5}}
	if got := folderState(t, m); !maps.Equal(got, want) {
		t.Fatalf("dossiers = %v", got)
	}

	acts, err := m.PendingActions(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, a := range acts {
		ops = append(ops, a.MessageID+" "+a.Op+" "+a.FolderID+" "+a.From)
	}
	wantOps := []string{"100 read  2", "101 flag  2", "101 !read  2", "101 move 257 2", "100 trash 3 2"}
	if !slices.Equal(ops, wantOps) {
		t.Fatalf("file = %q", ops)
	}

	if _, err := m.QueueMessageAction(ctx, OpDelete, []string{"100"}, "", 6); err != nil {
		t.Fatal(err)
	}
	if _, err := m.GetMessage(ctx, "100"); err != ErrNotFound {
		t.Fatalf("message supprimé : %v", err)
	}
	if n, _ := m.CountPendingActions(ctx); n != 6 {
		t.Fatalf("en attente = %d", n)
	}
}

// Tant qu'une action n'est pas confirmée, la synchronisation en lecture ne
// recrée, ne modifie ni ne supprime le message.
func TestPendingActionProtectsMessage(t *testing.T) {
	m, ctx := queueFixture(t)
	if _, err := m.QueueMessageAction(ctx, OpMove, []string{"100"}, "257", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := m.QueueMessageAction(ctx, OpDelete, []string{"101"}, "", 1); err != nil {
		t.Fatal(err)
	}
	// État du serveur, pas encore informé.
	if err := m.UpsertMessages(ctx, []Message{
		{ID: "100", FolderID: "2", Date: 1, Flags: "u"},
		{ID: "101", FolderID: "2", Date: 2},
	}); err != nil {
		t.Fatal(err)
	}
	if x, _ := m.GetMessage(ctx, "100"); x.FolderID != "257" {
		t.Fatalf("déplacement écrasé : %+v", x)
	}
	if _, err := m.GetMessage(ctx, "101"); err != ErrNotFound {
		t.Fatalf("message supprimé recréé : %v", err)
	}
	if gone, err := m.DeleteMessages(ctx, []string{"100"}); err != nil || len(gone) != 0 {
		t.Fatalf("supprimés = %v, err = %v", gone, err)
	}

	// Une fois l'action confirmée (ou refusée), le serveur fait foi.
	acts, _ := m.PendingActions(ctx, 10)
	if err := m.DeleteAction(ctx, acts[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := m.FailAction(ctx, acts[1].ID, "mail.PERM_DENIED", acts[1].From); err != nil {
		t.Fatal(err)
	}
	if err := m.UpsertMessages(ctx, []Message{
		{ID: "100", FolderID: "257", Date: 1, Flags: "u"},
		{ID: "101", FolderID: "2", Date: 2},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.GetMessage(ctx, "101"); err != nil {
		t.Fatalf("message refusé non rétabli : %v", err)
	}
	if st := folderState(t, m)["2"]; st[2] != 0 {
		t.Fatalf("dossier à relire : %v", st)
	}
	if n, _ := m.CountPendingActions(ctx); n != 0 {
		t.Fatalf("en attente = %d", n)
	}
}

func TestRetryAndResetSending(t *testing.T) {
	m, ctx := queueFixture(t)
	if _, err := m.QueueMessageAction(ctx, OpFlag, []string{"100"}, "", 1); err != nil {
		t.Fatal(err)
	}
	acts, _ := m.PendingActions(ctx, 10)
	if err := m.SetActionSending(ctx, acts[0].ID); err != nil {
		t.Fatal(err)
	}
	if acts, _ := m.PendingActions(ctx, 10); len(acts) != 0 {
		t.Fatal("action en cours d'envoi listée")
	}
	if err := m.ResetSending(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.RetryAction(ctx, acts[0].ID, 2, 5000, "service.FAILURE"); err != nil {
		t.Fatal(err)
	}
	got, _ := m.PendingActions(ctx, 10)
	if len(got) != 1 || got[0].Attempts != 2 || got[0].NextAt != 5000 {
		t.Fatalf("actions = %+v", got)
	}
}
