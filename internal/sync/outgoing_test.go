package sync

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/store"
)

// draft met un message dans la boîte d'envoi, avec une pièce jointe.
func (f *fixture) draft(t *testing.T, d Draft, files map[string]string) int64 {
	t.Helper()
	for name, content := range files {
		of, err := SaveOutFile(f.engine.Vault, f.engine.MailDir, func(w io.Writer) error {
			_, err := io.WriteString(w, content)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		of.Name, of.ContentType = name, "text/plain"
		d.Files = append(d.Files, of)
	}
	num, err := QueueDraft(context.Background(), f.engine.Mailbox, d, 0, f.engine.now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	return num
}

func outboxFiles(t *testing.T, f *fixture) []string {
	t.Helper()
	entries, _ := os.ReadDir(filepath.Join(f.engine.MailDir, outboxDir))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestSendDraft(t *testing.T) {
	f := newFixture(t)
	orig := f.srv.add("2", time.Hour, "question")
	f.run(t)

	f.draft(t, Draft{
		To: []Address{{Email: "alice@example.test"}}, Subject: "Re: question", Text: "réponse",
		OrigID: orig, ReplyType: carbonio.ReplyTypeReply,
	}, map[string]string{"note.txt": "contenu de la note"})
	if files := outboxFiles(t, f); len(files) != 1 {
		t.Fatalf("pièces jointes enregistrées : %v", files)
	}
	// Le fichier est chiffré sur le disque.
	raw, _ := os.ReadFile(filepath.Join(f.engine.MailDir, outboxDir, outboxFiles(t, f)[0]))
	if strings.Contains(string(raw), "contenu de la note") {
		t.Fatal("pièce jointe en clair sur le disque")
	}

	res := f.run(t)
	if res.Sent != 1 || res.Unsent != 0 || len(f.srv.sent) != 1 {
		t.Fatalf("résultat = %+v, envoyés = %d", res, len(f.srv.sent))
	}
	sm := f.srv.sent[0]
	if sm.msg.Subject != "Re: question" || sm.msg.OrigID != orig || sm.files["note.txt"] != "contenu de la note" {
		t.Fatalf("message envoyé = %+v", sm)
	}
	if list, _ := ListOutgoing(context.Background(), f.engine.Mailbox); len(list) != 0 {
		t.Fatalf("boîte d'envoi = %+v", list)
	}
	if files := outboxFiles(t, f); len(files) != 0 {
		t.Fatalf("fichiers restants : %v", files)
	}
	// La même passe a lu la copie dans « Envoyés » et le drapeau « répondu ».
	if m := f.local(t, orig); !strings.Contains(m.Flags, "r") {
		t.Fatalf("original : %+v", m)
	}
	f.assertSame(t)
}

// Hors ligne, le message attend ; refusé, il reste dans la boîte d'envoi.
func TestSendDraftOfflineThenRejected(t *testing.T) {
	f := newFixture(t)
	f.run(t)
	num := f.draft(t, Draft{To: []Address{{Email: "nobody@example.test"}}, Subject: "s"},
		map[string]string{"a.txt": "a"})

	f.srv.unreachable = true
	if _, err := f.engine.Run(context.Background()); err == nil {
		t.Fatal("passe hors ligne sans erreur")
	}
	f.srv.unreachable = false

	f.srv.sendErr = &carbonio.ServerError{Code: "mail.SEND_ABORTED_ADDRESS_FAILURE"}
	res := f.run(t)
	if res.Unsent != 1 || res.Rejected != 0 || len(f.srv.sent) != 0 {
		t.Fatalf("résultat = %+v", res)
	}
	list, err := ListOutgoing(context.Background(), f.engine.Mailbox)
	if err != nil || len(list) != 1 || !list[0].Failed || list[0].Cause != "mail.SEND_ABORTED_ADDRESS_FAILURE" ||
		list[0].Num != num || list[0].Draft.Files[0].Name != "a.txt" {
		t.Fatalf("boîte d'envoi = %+v, %v", list, err)
	}
	// Pas renvoyé tant que l'utilisateur ne l'a pas corrigé.
	f.srv.sendErr = nil
	calls := f.srv.calls["SendMessage"]
	f.run(t)
	if f.srv.calls["SendMessage"] != calls {
		t.Fatalf("envois : %d", f.srv.calls["SendMessage"])
	}

	// Corrigé : remplace le message refusé, garde la pièce jointe.
	d := list[0].Draft
	d.To = []Address{{Email: "alice@example.test"}}
	if _, err := QueueDraft(context.Background(), f.engine.Mailbox, d, num, 0); err != nil {
		t.Fatal(err)
	}
	f.run(t)
	if len(f.srv.sent) != 1 || f.srv.sent[0].files["a.txt"] != "a" {
		t.Fatalf("envoyés = %+v", f.srv.sent)
	}
	if _, err := f.engine.Mailbox.GetOutgoing(context.Background(), num); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("ancien message : %v", err)
	}
}

// Faute passagère : nouvel essai plus tard.
func TestSendDraftTransient(t *testing.T) {
	f := newFixture(t)
	f.run(t)
	f.draft(t, Draft{To: []Address{{Email: "alice@example.test"}}, Subject: "s"}, nil)
	f.srv.sendErr = &carbonio.ServerError{Code: "service.FAILURE"}
	res := f.run(t)
	if res.Unsent != 0 || res.Pending != 1 {
		t.Fatalf("résultat = %+v", res)
	}
	// Nouvel essai après le délai : même identifiant d'envoi (le serveur
	// reconnaît un envoi déjà fait).
	f.srv.sendErr = nil
	f.engine.Now = func() time.Time { return now.Add(2 * time.Minute) }
	if res := f.run(t); res.Sent != 1 {
		t.Fatalf("résultat = %+v", res)
	}
	if len(f.srv.suids) != 2 || f.srv.suids[0] == "" || f.srv.suids[0] != f.srv.suids[1] {
		t.Fatalf("suid = %q", f.srv.suids)
	}

	// Autre message : autre identifiant.
	f.draft(t, Draft{To: []Address{{Email: "alice@example.test"}}, Subject: "t"}, nil)
	f.run(t)
	if len(f.srv.suids) != 3 || f.srv.suids[2] == f.srv.suids[0] {
		t.Fatalf("suid = %q", f.srv.suids)
	}
}
