package store

import (
	"context"
	"errors"
	"testing"
)

func TestOutgoing(t *testing.T) {
	ctx := context.Background()
	m := openTestMailbox(t)

	n1, err := m.QueueOutgoing(ctx, `{"subject":"a"}`, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.QueueMessageAction(ctx, OpRead, []string{"absent"}, "", 11); err != nil {
		t.Fatal(err)
	}
	acts, err := m.PendingActions(ctx, 10)
	if err != nil || len(acts) != 1 || acts[0].Entity != EntityOutgoing || acts[0].Op != OpSend {
		t.Fatalf("actions = %+v, %v", acts, err)
	}
	if err := m.FailAction(ctx, acts[0].ID, "mail.SEND_FAILURE"); err != nil {
		t.Fatal(err)
	}
	list, err := m.ListOutgoing(ctx)
	if err != nil || len(list) != 1 || list[0].Status != StatusError || list[0].Error != "mail.SEND_FAILURE" {
		t.Fatalf("boîte d'envoi = %+v, %v", list, err)
	}

	// Message corrigé : il remplace le refusé.
	n2, err := m.QueueOutgoing(ctx, `{"subject":"b"}`, n1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.GetOutgoing(ctx, n1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ancien message : %v", err)
	}
	list, _ = m.ListOutgoing(ctx)
	if len(list) != 1 || list[0].Num != n2 || list[0].Status != StatusPending || list[0].Draft != `{"subject":"b"}` {
		t.Fatalf("boîte d'envoi = %+v", list)
	}

	if err := m.DeleteOutgoing(ctx, n2); err != nil {
		t.Fatal(err)
	}
	if n, _ := m.CountPendingActions(ctx); n != 0 {
		t.Fatalf("actions restantes : %d", n)
	}
	if list, _ = m.ListOutgoing(ctx); len(list) != 0 {
		t.Fatalf("boîte d'envoi = %+v", list)
	}
}
