package sync

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/store"
	"github.com/RaoH37/rdesktop/internal/vault"
)

// Envoi des messages rédigés (boîte d'envoi), même principe que les autres
// actions (outbox.go) : le message est enregistré dans la base (table
// outgoing, JSON de Draft) et ses pièces jointes copiées, chiffrées, dans
// <dossier des mails>/outbox ; la passe suivante l'envoie (upload des pièces
// jointes puis SendMsgRequest) et l'efface. Refusé définitivement (adresse
// invalide, message trop gros…), il reste dans la boîte d'envoi, en erreur,
// et Result.Unsent fait prévenir l'utilisateur, qui le corrige ou l'abandonne.
//
// Envoi sans doublon : chaque message reçoit à sa mise en boîte d'envoi un
// identifiant d'envoi aléatoire (Draft.SendUID, suid de SendMsgRequest),
// le même à chaque essai. Un envoi dont la réponse se perd est refait à la
// passe suivante ; le serveur reconnaît le suid et ne renvoie pas le message.
// Limite : il ne retient que les 5 derniers suid de la boîte, en mémoire
// (oubliés au redémarrage du serveur).

// outboxDir : sous-dossier des pièces jointes à envoyer.
const outboxDir = "outbox"

// Draft est un message de la boîte d'envoi (colonne outgoing.draft).
type Draft struct {
	To        []Address `json:"to,omitempty"`
	Cc        []Address `json:"cc,omitempty"`
	Bcc       []Address `json:"bcc,omitempty"`
	Subject   string    `json:"subject"`
	Text      string    `json:"text"`
	OrigID    string    `json:"orig,omitempty"` // message auquel il répond, ou transféré
	ReplyType string    `json:"rt,omitempty"`   // carbonio.ReplyTypeReply, ReplyTypeForward
	Files     []OutFile `json:"files,omitempty"`
	SendUID   string    `json:"suid,omitempty"` // identifiant d'envoi, voir QueueDraft
}

// OutFile est une pièce jointe d'un message de la boîte d'envoi : Store est
// le nom de son fichier chiffré (voir SaveOutFile).
type OutFile struct {
	Name        string `json:"name"`
	ContentType string `json:"type,omitempty"`
	Size        int64  `json:"size"`
	Store       string `json:"store"`
}

// Outgoing est un message de la boîte d'envoi, lu dans la base.
type Outgoing struct {
	Num    int64
	Draft  Draft
	Failed bool   // refusé par le serveur
	Cause  string // code de faute du refus
}

// QueueDraft ajoute d à la boîte d'envoi (replace > 0 : remplace ce message
// refusé). Ses pièces jointes doivent déjà être enregistrées (SaveOutFile).
// Il reçoit un nouvel identifiant d'envoi (un message corrigé est un autre
// envoi).
func QueueDraft(ctx context.Context, mb *store.Mailbox, d Draft, replace, now int64) (int64, error) {
	d.SendUID = newSendUID()
	raw, err := json.Marshal(d)
	if err != nil {
		return 0, err
	}
	return mb.QueueOutgoing(ctx, string(raw), replace, now)
}

// newSendUID : identifiant d'envoi aléatoire (128 bits).
func newSendUID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// ListOutgoing renvoie la boîte d'envoi.
func ListOutgoing(ctx context.Context, mb *store.Mailbox) ([]Outgoing, error) {
	rows, err := mb.ListOutgoing(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Outgoing, 0, len(rows))
	for _, r := range rows {
		o := Outgoing{Num: r.Num, Failed: r.Status == store.StatusError, Cause: r.Error}
		if err := json.Unmarshal([]byte(r.Draft), &o.Draft); err != nil {
			return nil, fmt.Errorf("boîte d'envoi : %w", err)
		}
		out = append(out, o)
	}
	return out, nil
}

// GetDraft relit un message de la boîte d'envoi (store.ErrNotFound s'il n'y
// est plus).
func GetDraft(ctx context.Context, mb *store.Mailbox, num int64) (Draft, error) {
	var d Draft
	o, err := mb.GetOutgoing(ctx, num)
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal([]byte(o.Draft), &d); err != nil {
		return d, fmt.Errorf("boîte d'envoi : %w", err)
	}
	return d, nil
}

// SaveOutFile enregistre, chiffré, le contenu écrit par write dans le
// dossier des pièces jointes à envoyer, et renvoie le fichier (Store et
// Size ; Name et ContentType sont à remplir par l'appelant). En cas
// d'erreur, rien ne reste sur le disque.
func SaveOutFile(v *vault.Vault, mailDir string, write func(io.Writer) error) (OutFile, error) {
	dir := filepath.Join(mailDir, outboxDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return OutFile{}, err
	}
	var rnd [16]byte
	rand.Read(rnd[:])
	name := hex.EncodeToString(rnd[:]) + ".att"
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return OutFile{}, err
	}
	n, err := writeOutFile(v, f, name, write)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		return OutFile{}, err
	}
	return OutFile{Store: name, Size: n}, nil
}

func writeOutFile(v *vault.Vault, f *os.File, name string, write func(io.Writer) error) (int64, error) {
	w, err := v.NewWriter(f, outAAD(name))
	if err != nil {
		return 0, err
	}
	cw := &countWriter{w: w}
	if err := write(cw); err != nil {
		w.Close()
		return 0, err
	}
	return cw.n, w.Close()
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// OpenOutFile ouvre en lecture le contenu déchiffré d'une pièce jointe à
// envoyer.
func OpenOutFile(v *vault.Vault, mailDir, store string) (io.ReadCloser, error) {
	if store == "" || filepath.Base(store) != store {
		return nil, fmt.Errorf("pièce jointe : nom de fichier incorrect")
	}
	f, err := os.Open(filepath.Join(mailDir, outboxDir, store))
	if err != nil {
		return nil, err
	}
	r, err := v.NewReader(f, outAAD(store))
	if err != nil {
		f.Close()
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{r, f}, nil
}

// RemoveOutFiles efface les fichiers des pièces jointes files.
func RemoveOutFiles(mailDir string, files []OutFile) {
	for _, f := range files {
		if f.Store != "" && filepath.Base(f.Store) == f.Store {
			os.Remove(filepath.Join(mailDir, outboxDir, f.Store))
		}
	}
}

// outAAD lie le contenu chiffré au nom de son fichier.
func outAAD(store string) []byte { return []byte("out:" + store) }

// sendOutgoing envoie un message de la boîte d'envoi, puis l'efface (ligne
// et pièces jointes). Déjà absent (envoyé, ou abandonné) : rien à faire.
func (e *Engine) sendOutgoing(ctx context.Context, a store.Action) error {
	num, err := strconv.ParseInt(a.ItemID, 10, 64)
	if err != nil {
		return fmt.Errorf("boîte d'envoi : numéro %q incorrect", a.ItemID)
	}
	d, err := GetDraft(ctx, e.Mailbox, num)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	msg := carbonio.OutMessage{
		To: d.To, Cc: d.Cc, Bcc: d.Bcc, Subject: d.Subject, Text: d.Text,
		OrigID: d.OrigID, ReplyType: d.ReplyType, SendUID: d.SendUID,
	}
	for _, f := range d.Files {
		msg.Files = append(msg.Files, carbonio.OutFile{
			Name: f.Name, ContentType: f.ContentType, Size: f.Size,
			Open: func() (io.ReadCloser, error) { return OpenOutFile(e.Vault, e.MailDir, f.Store) },
		})
	}
	if err := e.do(ctx, func(r Remote) error { return r.SendMessage(ctx, msg) }); err != nil {
		return err
	}
	e.log().Info("message envoyé", "outgoing", num, "files", len(d.Files))
	// Envoyé : l'effacer même si ctx vient d'être annulé (sinon il repartirait).
	if err := e.Mailbox.DeleteOutgoing(context.WithoutCancel(ctx), num); err != nil {
		return err
	}
	RemoveOutFiles(e.MailDir, d.Files)
	return nil
}
