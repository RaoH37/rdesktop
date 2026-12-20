// Package sync synchronise la base locale d'un compte avec le serveur
// Carbonio.
//
// Une passe commence par envoyer les actions locales en attente (voir
// outbox.go). Puis, sans SyncRequest (option ActiveSync payante), la lecture
// se déroule ainsi :
//  1. GetFolderRequest : la liste des dossiers remplace la liste locale ;
//     GetTagRequest, de même pour les tags ;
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
// L'UI est prévenue (OnChange) dès que la liste des dossiers est enregistrée,
// puis au fil des pages d'en-têtes et des .eml (au plus une fois par
// NotifyEvery), et à la fin de la lecture : à la première synchronisation,
// la Réception (lue en premier, voir folderPriority) s'affiche sans attendre
// les autres dossiers.
//
// Le nom du package masque le "sync" de la stdlib : l'importer avec un alias,
// par ex. `appsync "github.com/RaoH37/rdesktop/internal/sync"`.
package sync

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/mail"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	stdsync "sync"
	"time"

	"github.com/RaoH37/rdesktop/internal/applog"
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
	MsgAction(ctx context.Context, op string, ids []string, folderID string) error
	SetFolderColor(ctx context.Context, id, color string) error
	CreateFolder(ctx context.Context, parentID, name string) (carbonio.Folder, error)
	Tags(ctx context.Context) ([]carbonio.Tag, error)
	CreateTag(ctx context.Context, name, color string) (carbonio.Tag, error)
	RenameTag(ctx context.Context, id, name string) error
	SetTagColor(ctx context.Context, id, color string) error
	DeleteTag(ctx context.Context, id string) error
	SendMessage(ctx context.Context, msg carbonio.OutMessage) error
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
	// OnFolder : dossier dont les en-têtes sont en cours de lecture ou de
	// rapprochement ; "" quand la lecture des en-têtes est finie (ou a
	// échoué). Appelé depuis la goroutine de la passe.
	OnFolder func(folderID string)
	// NotifyEvery : délai minimal entre deux OnChange en cours de passe
	// (chaque OnChange fait relire le dossier affiché).
	// 0 : DefaultNotifyEvery.
	NotifyEvery time.Duration
	Log         *slog.Logger // nil : aucun journal (métadonnées seulement, voir applog)

	mu         stdsync.Mutex // une passe à la fois
	lastNotify time.Time     // dernier OnChange (protégé par mu)

	// remote est partagé entre la passe en cours et FetchBody.
	remoteMu  stdsync.Mutex
	remote    Remote
	remoteGen int // incrémenté à chaque connexion
}

// DefaultNotifyEvery : voir Engine.NotifyEvery.
const DefaultNotifyEvery = time.Second

// Result résume une passe.
type Result struct {
	Sent       int // actions locales envoyées au serveur
	Rejected   int // actions refusées par le serveur, annulées localement
	Unsent     int // messages refusés par le serveur, gardés dans la boîte d'envoi
	Pending    int // actions qui restent à envoyer à la fin de la passe
	Updated    int // en-têtes ajoutés ou modifiés
	Deleted    int // messages supprimés localement
	Bodies     int // .eml téléchargés
	BodyErrors int // .eml en échec (réessayés à la passe suivante)
}

// Run fait une passe complète de synchronisation : envoi des actions locales
// (outbox.go), puis lecture.
func (e *Engine) Run(ctx context.Context) (res Result, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	start := time.Now()
	defer func() {
		res.Pending, _ = e.Mailbox.CountPendingActions(context.WithoutCancel(ctx))
		e.logPass(res, err, time.Since(start))
	}()
	if err := e.flushQueue(ctx, &res); err != nil {
		return res, err
	}
	if err := e.syncHeaders(ctx, &res); err != nil {
		return res, err
	}
	err = e.syncBodies(ctx, &res)
	if err == nil {
		err = e.syncCc(ctx)
	}
	if res.Bodies > 0 {
		e.changed()
	}
	return res, err
}

// syncCc lit les Cc des .eml stockés qui ne l'ont pas encore été (téléchargés
// avant la colonne messages.cc) ; les nouveaux le sont dès le téléchargement.
func (e *Engine) syncCc(ctx context.Context) error {
	refs, err := e.Mailbox.MessagesWithoutCc(ctx, 1_000_000)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		if err := e.readCc(ctx, ref); err != nil {
			return err
		}
	}
	if len(refs) > 0 {
		e.changedSoon()
	}
	return nil
}

// readCc lit l'en-tête Cc du .eml de ref et l'enregistre. Un .eml illisible
// compte comme sans Cc (pas de nouvel essai à chaque passe) ; seule une
// erreur de la base est renvoyée.
func (e *Engine) readCc(ctx context.Context, ref store.MessageRef) error {
	var cc []Address
	if body, err := OpenBody(e.Vault, e.MailDir, ref.ID); err != nil {
		e.log().Debug("Cc non lus", "msg_id", ref.ID, applog.Err(err))
	} else {
		msg, err := mail.ReadMessage(body)
		if err != nil {
			e.log().Debug("Cc non lus", "msg_id", ref.ID, applog.Err(err))
		} else {
			cc = carbonio.ParseAddressList(msg.Header["Cc"])
		}
		body.Close()
	}
	col, err := ccColumn(cc)
	if err != nil {
		return err
	}
	return e.Mailbox.SetCc(ctx, ref.ID, ref.Rev, col)
}

func (e *Engine) syncHeaders(ctx context.Context, res *Result) error {
	var remote []carbonio.Folder
	if err := e.do(ctx, func(r Remote) (err error) {
		remote, err = r.Folders(ctx)
		return err
	}); err != nil {
		return fmt.Errorf("liste des dossiers: %w", err)
	}
	rows := make([]store.Folder, len(remote))
	for i, f := range remote {
		rows[i] = folderRow(f)
	}
	removed, err := e.Mailbox.ReplaceFolders(ctx, rows)
	if err != nil {
		return err
	}
	e.removeBodies(removed)
	res.Deleted += len(removed)
	if err := e.syncTags(ctx); err != nil {
		return err
	}
	e.changed() // les dossiers s'affichent sans attendre les en-têtes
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

	if len(todo) > 0 {
		defer e.folder("")
	}

	// Étape 2 : ajouts et modifications, dans tous les dossiers d'abord.
	slices.SortStableFunc(todo, func(a, b store.Folder) int { return compareFolders(a.ID, b.ID) })
	for _, f := range todo {
		e.folder(f.ID)
		query := carbonio.InFolderQuery(f.ID)
		if f.SyncedModSeq > 0 {
			query = carbonio.ModifiedSinceQuery(f.ID, f.SyncedModSeq)
		} else {
			e.log().Debug("parcours complet du dossier", "folder", f.ID, "count", f.Count)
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
	// Tous les dossiers à jour l'étaient à cet instant (dernière synchronisation).
	return e.Mailbox.MarkFoldersChecked(ctx, e.now().UnixMilli())
}

// syncTags remplace la liste locale des tags par celle du serveur.
func (e *Engine) syncTags(ctx context.Context) error {
	var remote []carbonio.Tag
	if err := e.do(ctx, func(r Remote) (err error) {
		remote, err = r.Tags(ctx)
		return err
	}); err != nil {
		return fmt.Errorf("liste des tags: %w", err)
	}
	rows := make([]store.Tag, len(remote))
	for i, t := range remote {
		rows[i] = tagRow(t)
	}
	return e.Mailbox.ReplaceTags(ctx, rows)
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
	e.folder(f.ID)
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
	if gone, err = e.Mailbox.DeleteMessages(ctx, gone); err != nil {
		return 0, err
	}
	e.removeBodies(gone)
	if len(gone) > 0 {
		e.changedSoon()
	}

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
// en-têtes. Renvoie le nombre d'en-têtes enregistrés.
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
			sm, err := messageRow(m)
			if err != nil {
				return total, err
			}
			msgs = append(msgs, sm)
		}
		if err := e.Mailbox.UpsertMessages(ctx, msgs); err != nil {
			return total, err
		}
		total += len(msgs)
		if len(msgs) > 0 {
			e.changedSoon()
		}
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
			e.changedSoon()
		case errors.Is(err, carbonio.ErrNotFound):
			// Supprimé entre-temps : la prochaine passe le retirera.
		case ctx.Err() != nil, errors.Is(err, carbonio.ErrUnreachable), errors.Is(err, carbonio.ErrAuthExpired):
			return fmt.Errorf("contenu du message %s: %w", ref.ID, err)
		default:
			res.BodyErrors++
			e.log().Debug("contenu non téléchargé", "msg_id", ref.ID, applog.Err(err))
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
	if err := e.Mailbox.SetBodyRev(ctx, ref.ID, ref.Rev); err != nil {
		return err
	}
	return e.readCc(ctx, ref)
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
		RemoveBody(e.MailDir, id)
	}
}

// RemoveBody efface le .eml local d'un message (sans erreur s'il n'existe pas).
func RemoveBody(mailDir, id string) { os.Remove(emlPath(mailDir, id)) }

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
	e.log().Info("token refusé, reconnexion")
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
		return nil, 0, &connectError{err}
	}
	e.remote = r
	e.remoteGen++
	return r, e.remoteGen, nil
}

// connectError : échec de la connexion (et non de l'appel lui-même). Une
// faute renvoyée par l'authentification ne doit pas passer pour un refus de
// l'action envoyée.
type connectError struct{ err error }

func (c *connectError) Error() string { return c.err.Error() }
func (c *connectError) Unwrap() error { return c.err }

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

// CreateFolder crée un dossier sur le serveur (connexion nécessaire : pas
// de dossier provisoire hors ligne), puis l'enregistre tout de suite dans la
// base ; la passe suivante le complète. Peut tourner pendant une passe, comme
// FetchBody. Renvoie l'ID du dossier.
func (e *Engine) CreateFolder(ctx context.Context, parentID, name string) (string, error) {
	var f carbonio.Folder
	if err := e.do(ctx, func(r Remote) (err error) {
		f, err = r.CreateFolder(ctx, parentID, name)
		return err
	}); err != nil {
		return "", err
	}
	if err := e.Mailbox.UpsertFolder(ctx, folderRow(f)); err != nil {
		return "", err
	}
	return f.ID, nil
}

// CreateTag crée un tag sur le serveur (connexion nécessaire, comme
// CreateFolder), puis l'enregistre tout de suite dans la base. Renvoie son ID.
func (e *Engine) CreateTag(ctx context.Context, name, color string) (string, error) {
	var t carbonio.Tag
	if err := e.do(ctx, func(r Remote) (err error) {
		t, err = r.CreateTag(ctx, name, color)
		return err
	}); err != nil {
		return "", err
	}
	if err := e.Mailbox.UpsertTag(ctx, tagRow(t)); err != nil {
		return "", err
	}
	return t.ID, nil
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

func (e *Engine) log() *slog.Logger { return applog.Or(e.Log) }

// logPass résume une passe : Info si elle a changé quelque chose, Debug si
// rien n'a bougé (une passe toutes les 5 min), Warn en cas d'échec.
func (e *Engine) logPass(res Result, err error, d time.Duration) {
	attrs := []any{"ms", d.Milliseconds(),
		"sent", res.Sent, "rejected", res.Rejected, "pending", res.Pending,
		"updated", res.Updated, "deleted", res.Deleted,
		"bodies", res.Bodies, "body_errors", res.BodyErrors}
	switch {
	case err != nil:
		e.log().Warn("passe de synchronisation en échec", append(attrs, applog.Err(err))...)
	case res.Sent+res.Rejected+res.Updated+res.Deleted+res.Bodies+res.BodyErrors > 0:
		e.log().Info("passe de synchronisation", attrs...)
	default:
		e.log().Debug("passe de synchronisation", attrs...)
	}
}

// changed prévient l'UI que la base a changé (appelé pendant une passe).
func (e *Engine) changed() {
	e.lastNotify = time.Now()
	if e.OnChange != nil {
		e.OnChange()
	}
}

// folder signale le dossier en cours (voir OnFolder).
func (e *Engine) folder(id string) {
	if e.OnFolder != nil {
		e.OnFolder(id)
	}
}

// changedSoon : comme changed, mais au plus une fois par NotifyEvery. Les
// changements tus seront signalés par un appel suivant ou par le changed de
// fin de lecture.
func (e *Engine) changedSoon() {
	every := e.NotifyEvery
	if every <= 0 {
		every = DefaultNotifyEvery
	}
	if time.Since(e.lastNotify) >= every {
		e.changed()
	}
}

// compareFolders ordonne la lecture des dossiers (voir folderPriority), puis
// par ID numérique.
func compareFolders(a, b string) int {
	if c := cmp.Compare(folderPriority(a), folderPriority(b)); c != 0 {
		return c
	}
	na, errA := strconv.Atoi(a)
	nb, errB := strconv.Atoi(b)
	if errA == nil && errB == nil {
		return cmp.Compare(na, nb)
	}
	return strings.Compare(a, b)
}

// folderPriority : Réception d'abord, puis Envoyés et Brouillons, puis les
// autres dossiers (ceux de l'utilisateur), Corbeille et Spam ensuite, et les
// ID non numériques (dossiers partagés « zid:id ») en dernier.
func folderPriority(id string) int {
	switch id {
	case "2":
		return 0
	case "5", "6":
		return 1
	case "3", "4":
		return 3
	}
	if _, err := strconv.Atoi(id); err != nil {
		return 4
	}
	return 2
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
