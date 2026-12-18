// Package sync synchronise la base locale d'un compte avec le serveur
// Carbonio, en lecture pour l'instant.
//
// Sans SyncRequest (option ActiveSync payante), une passe se déroule ainsi :
//  1. GetFolderRequest : la liste des dossiers remplace la liste locale ;
//  2. pour chaque dossier dont i4ms a changé (ou dont le nombre de messages
//     diffère) : SearchRequest `inid:"X" modseq:>N` (parcours complet la
//     première fois) → en-têtes ajoutés ou modifiés, y compris les messages
//     arrivés par déplacement ;
//  3. une fois tous les dossiers mis à jour (pour qu'un déplacement ne soit
//     pas pris pour une suppression), si le nombre local diffère de n :
//     liste des ID du serveur et suppression des messages locaux absents ;
//  4. synced_modseq du dossier = i4ms lu à l'étape 1 ;
//  5. téléchargement des .eml des N derniers jours qui manquent.
//
// Le nom du package masque le "sync" de la stdlib : l'importer avec un alias,
// par ex. `appsync "github.com/RaoH37/rdesktop/internal/sync"`.
package sync

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	stdsync "sync"
	"time"

	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/store"
	"github.com/RaoH37/rdesktop/internal/vault"
)

// Remote est la partie de carbonio.Mailbox utilisée par le moteur
// (remplacée par un faux serveur en mémoire dans les tests).
type Remote interface {
	Folders(ctx context.Context) ([]carbonio.Folder, error)
	Search(ctx context.Context, query string, offset, limit int) (carbonio.Page, error)
	SearchIDs(ctx context.Context, query string, offset, limit int) (ids []string, more bool, err error)
	Content(ctx context.Context, id string) (io.ReadCloser, error)
}

// Connector fournit un Remote authentifié. renew vaut true quand le token
// courant vient d'être refusé : il faut se reconnecter.
type Connector func(ctx context.Context, renew bool) (Remote, error)

// Engine synchronise un compte. Une seule passe à la fois.
type Engine struct {
	Mailbox  *store.Mailbox
	Vault    *vault.Vault
	MailDir  string
	Connect  Connector
	BodyDays int              // contenu des N derniers jours ; 0 : aucun
	PageSize int              // 0 : carbonio.MaxPageSize
	Now      func() time.Time // nil : time.Now
	OnChange func()           // dossiers ou en-têtes modifiés dans la base

	mu stdsync.Mutex // une passe à la fois

	// remote est partagé entre la passe en cours et FetchBody.
	remoteMu  stdsync.Mutex
	remote    Remote
	remoteGen int // incrémenté à chaque connexion
}

// Result résume une passe.
type Result struct {
	Updated    int // en-têtes ajoutés ou modifiés
	Deleted    int // messages supprimés localement
	Bodies     int // .eml téléchargés
	BodyErrors int // .eml en échec (réessayés à la passe suivante)
}

// Run fait une passe complète de synchronisation.
func (e *Engine) Run(ctx context.Context) (Result, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	var res Result
	if err := e.syncHeaders(ctx, &res); err != nil {
		return res, err
	}
	err := e.syncBodies(ctx, &res)
	if res.Bodies > 0 {
		e.changed()
	}
	return res, err
}

func (e *Engine) syncHeaders(ctx context.Context, res *Result) error {
	var remote []carbonio.Folder
	if err := e.do(ctx, func(r Remote) (err error) {
		remote, err = r.Folders(ctx)
		return err
	}); err != nil {
		return fmt.Errorf("liste des dossiers: %w", err)
	}
	sealed := make([]store.Folder, len(remote))
	for i, f := range remote {
		sealed[i] = sealFolder(e.Vault, f)
	}
	removed, err := e.Mailbox.ReplaceFolders(ctx, sealed)
	if err != nil {
		return err
	}
	e.removeBodies(removed)
	res.Deleted += len(removed)
	defer e.changed()

	folders, err := e.Mailbox.ListFolders(ctx)
	if err != nil {
		return err
	}
	var todo []store.Folder
	for _, f := range folders {
		n, err := e.Mailbox.CountMessages(ctx, f.ID)
		if err != nil {
			return err
		}
		if f.ServerModSeq != f.SyncedModSeq || n != f.Count {
			todo = append(todo, f)
		}
	}

	// Étape 2 : ajouts et modifications, dans tous les dossiers d'abord.
	for _, f := range todo {
		query := carbonio.InFolderQuery(f.ID)
		if f.SyncedModSeq > 0 {
			query = carbonio.ModifiedSinceQuery(f.ID, f.SyncedModSeq)
		}
		n, err := e.fetchHeaders(ctx, query)
		res.Updated += n
		if err != nil {
			return fmt.Errorf("dossier %s: %w", f.ID, err)
		}
	}

	// Étapes 3 et 4 : suppressions, puis dossier marqué à jour.
	for _, f := range todo {
		deleted, err := e.reconcile(ctx, f, res)
		res.Deleted += deleted
		if err != nil {
			return fmt.Errorf("dossier %s: %w", f.ID, err)
		}
		if err := e.Mailbox.SetFolderSynced(ctx, f.ID, f.ServerModSeq); err != nil {
			return err
		}
	}
	return nil
}

// reconcile aligne la liste des messages d'un dossier sur celle du serveur
// quand les nombres diffèrent : supprime les messages locaux absents du
// serveur, et refait un parcours complet s'il en manque localement (une
// pagination décalée par des suppressions pendant le parcours).
func (e *Engine) reconcile(ctx context.Context, f store.Folder, res *Result) (deleted int, err error) {
	n, err := e.Mailbox.CountMessages(ctx, f.ID)
	if err != nil || n == f.Count {
		return 0, err
	}
	server := map[string]bool{}
	query := carbonio.InFolderQuery(f.ID)
	for offset := 0; ; {
		var ids []string
		var more bool
		if err := e.do(ctx, func(r Remote) (err error) {
			ids, more, err = r.SearchIDs(ctx, query, offset, e.pageSize())
			return err
		}); err != nil {
			return 0, err
		}
		for _, id := range ids {
			server[id] = true
		}
		offset += len(ids)
		if !more || len(ids) == 0 {
			break
		}
	}

	local, err := e.Mailbox.FolderMessageIDs(ctx, f.ID)
	if err != nil {
		return 0, err
	}
	var gone []string
	missing := len(server)
	for _, id := range local {
		if server[id] {
			missing--
		} else {
			gone = append(gone, id)
		}
	}
	if err := e.Mailbox.DeleteMessages(ctx, gone); err != nil {
		return 0, err
	}
	e.removeBodies(gone)

	if missing > 0 {
		updated, err := e.fetchHeaders(ctx, query)
		res.Updated += updated
		if err != nil {
			return len(gone), err
		}
	}
	return len(gone), nil
}

// fetchHeaders parcourt toutes les pages d'une recherche et enregistre les
// en-têtes chiffrés. Renvoie le nombre d'en-têtes enregistrés.
func (e *Engine) fetchHeaders(ctx context.Context, query string) (int, error) {
	total := 0
	for offset := 0; ; {
		var page carbonio.Page
		if err := e.do(ctx, func(r Remote) (err error) {
			page, err = r.Search(ctx, query, offset, e.pageSize())
			return err
		}); err != nil {
			return total, err
		}
		msgs := make([]store.Message, 0, len(page.Messages))
		for _, m := range page.Messages {
			sm, err := sealMessage(e.Vault, m)
			if err != nil {
				return total, err
			}
			msgs = append(msgs, sm)
		}
		if err := e.Mailbox.UpsertMessages(ctx, msgs); err != nil {
			return total, err
		}
		total += len(msgs)
		offset += len(page.Messages)
		if !page.More || len(page.Messages) == 0 {
			return total, nil
		}
	}
}

// syncBodies télécharge les .eml manquants des BodyDays derniers jours, du
// plus récent au plus ancien. Un message en échec est compté puis ignoré
// jusqu'à la passe suivante ; une coupure réseau arrête la passe.
func (e *Engine) syncBodies(ctx context.Context, res *Result) error {
	if e.BodyDays <= 0 {
		return nil
	}
	since := e.now().AddDate(0, 0, -e.BodyDays).UnixMilli()
	refs, err := e.Mailbox.MessagesWithoutBody(ctx, since, 1_000_000)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		err := e.download(ctx, ref)
		switch {
		case err == nil:
			res.Bodies++
		case errors.Is(err, carbonio.ErrNotFound):
			// Supprimé entre-temps : la prochaine passe le retirera.
		case ctx.Err() != nil, errors.Is(err, carbonio.ErrUnreachable), errors.Is(err, carbonio.ErrAuthExpired):
			return fmt.Errorf("contenu du message %s: %w", ref.ID, err)
		default:
			res.BodyErrors++
		}
	}
	return nil
}

// download écrit le .eml chiffré dans un fichier temporaire, puis le renomme :
// un fichier présent est toujours complet.
func (e *Engine) download(ctx context.Context, ref store.MessageRef) (err error) {
	var body io.ReadCloser
	if err := e.do(ctx, func(r Remote) (err error) {
		body, err = r.Content(ctx, ref.ID)
		return err
	}); err != nil {
		return err
	}
	defer body.Close()

	tmp, err := os.CreateTemp(e.MailDir, tmpPrefix+"*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	w, err := e.Vault.NewWriter(tmp, emlAAD(ref.ID))
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, body); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: %w", carbonio.ErrUnreachable, err)
	}
	if err := w.Close(); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), emlPath(e.MailDir, ref.ID)); err != nil {
		return err
	}
	return e.Mailbox.SetBodyRev(ctx, ref.ID, ref.Rev)
}

// tmpPrefix : fichiers de téléchargement en cours, effacés au démarrage.
const tmpPrefix = ".dl-"

// CleanTemp efface les téléchargements interrompus.
func (e *Engine) CleanTemp() {
	files, _ := filepath.Glob(filepath.Join(e.MailDir, tmpPrefix+"*"))
	for _, f := range files {
		os.Remove(f)
	}
}

func (e *Engine) removeBodies(ids []string) {
	for _, id := range ids {
		os.Remove(emlPath(e.MailDir, id))
	}
}

// do appelle fn avec le Remote courant ; si le token est refusé, se
// reconnecte (une seule fois pour tous les appels concurrents) et réessaie
// une seule fois.
func (e *Engine) do(ctx context.Context, fn func(Remote) error) error {
	r, gen, err := e.getRemote(ctx, -1)
	if err != nil {
		return err
	}
	err = fn(r)
	if !errors.Is(err, carbonio.ErrAuthExpired) {
		return err
	}
	if r, _, err = e.getRemote(ctx, gen); err != nil {
		return err
	}
	return fn(r)
}

// getRemote renvoie le Remote courant, en se connectant s'il n'y en a pas.
// staleGen ≥ 0 : le Remote de cette génération a vu son token refusé ; on se
// reconnecte, sauf si un autre appel l'a déjà fait.
func (e *Engine) getRemote(ctx context.Context, staleGen int) (Remote, int, error) {
	e.remoteMu.Lock()
	defer e.remoteMu.Unlock()
	if e.remote != nil && e.remoteGen != staleGen {
		return e.remote, e.remoteGen, nil
	}
	r, err := e.Connect(ctx, staleGen >= 0)
	if err != nil {
		e.remote = nil
		return nil, 0, err
	}
	e.remote = r
	e.remoteGen++
	return r, e.remoteGen, nil
}

// FetchBody télécharge le .eml d'un message à la demande (message plus
// ancien que BodyDays, ou pas encore téléchargé). Peut tourner pendant une
// passe de synchronisation.
func (e *Engine) FetchBody(ctx context.Context, id string) error {
	m, err := e.Mailbox.GetMessage(ctx, id)
	if err != nil {
		return err
	}
	return e.download(ctx, store.MessageRef{ID: m.ID, Rev: m.Rev})
}

func (e *Engine) pageSize() int {
	if e.PageSize > 0 {
		return e.PageSize
	}
	return carbonio.MaxPageSize
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) changed() {
	if e.OnChange != nil {
		e.OnChange()
	}
}

// emlPath : chemin du .eml chiffré d'un message. Les ID qui ne sont pas de
// simples chiffres/lettres (ex. "zid:id" partagé) sont encodés en hexadécimal.
func emlPath(dir, id string) string {
	name := id
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-') {
			name = "x" + hex.EncodeToString([]byte(id))
			break
		}
	}
	return filepath.Join(dir, name+".eml")
}

// OpenBody ouvre en lecture le .eml déchiffré d'un message stocké localement.
// os.ErrNotExist s'il n'a pas été téléchargé.
func OpenBody(v *vault.Vault, mailDir, id string) (io.ReadCloser, error) {
	f, err := os.Open(emlPath(mailDir, id))
	if err != nil {
		return nil, err
	}
	r, err := v.NewReader(f, emlAAD(id))
	if err != nil {
		f.Close()
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{r, f}, nil
}
