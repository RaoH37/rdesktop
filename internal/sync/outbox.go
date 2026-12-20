package sync

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/RaoH37/rdesktop/internal/carbonio"
	"github.com/RaoH37/rdesktop/internal/store"
)

// Envoi des actions locales (sync_queue) au serveur, au début de chaque
// passe : la lecture qui suit voit donc l'état du serveur déjà à jour.
//
// Une action par élément et par appel (SendMsgRequest pour un message rédigé,
// voir outgoing.go ; MsgActionRequest pour un message,
// FolderActionRequest pour la couleur d'un dossier, TagActionRequest pour le
// nom, la couleur ou la suppression d'un tag ; nom et couleur sont lus dans
// la base au moment de l'envoi), dans l'ordre où l'utilisateur les a faites :
//   - succès : l'action est retirée de la file ;
//   - serveur injoignable, token refusé, connexion impossible : l'envoi
//     s'arrête, l'action reste en attente sans compter d'échec, la passe
//     échoue (et sera refaite après sync.RetryDelay) ;
//   - faute passagère du serveur (service.FAILURE…) : nouvel essai avec un
//     délai croissant, les actions suivantes du même message attendent ;
//     abandon après MaxAttempts ;
//   - refus définitif (message ou dossier introuvable, droits…) : l'action
//     passe en erreur et les dossiers concernés seront relus entièrement par
//     cette même passe, ce qui annule localement l'action (le serveur fait foi ;
//     les tags sont de toute façon relus à chaque passe).
//     Result.Rejected permet de prévenir l'utilisateur.

// MaxAttempts : nombre d'échecs passagers avant d'abandonner une action.
const MaxAttempts = 5

// queueBatch : actions envoyées au plus par passe.
const queueBatch = 1000

// Fautes passagères : l'action est réessayée plus tard.
var transientFaults = map[string]bool{
	"service.FAILURE":                 true,
	"service.TEMPORARILY_UNAVAILABLE": true,
	"service.RESOURCE_UNREACHABLE":    true,
	"mail.TRY_AGAIN":                  true,
	// Nouvel essai d'un envoi (même suid) reçu pendant le premier.
	"mail.SENDING_MESSAGE_IN_PENDING_STATE_TRY_AGAIN": true,
}

func (e *Engine) flushQueue(ctx context.Context, res *Result) error {
	actions, err := e.Mailbox.PendingActions(ctx, queueBatch)
	if err != nil {
		return err
	}
	waiting := map[string]bool{} // éléments dont une action attend son délai
	for _, a := range actions {
		key := a.Entity + ":" + a.ItemID
		if waiting[key] {
			continue
		}
		now := e.now()
		if a.NextAt > now.UnixMilli() {
			waiting[key] = true
			continue
		}
		if err := e.Mailbox.SetActionSending(ctx, a.ID); err != nil {
			return err
		}
		err := e.send(ctx, a)
		cause, verdict := classify(a, err)
		switch verdict {
		case sent:
			err = e.Mailbox.DeleteAction(ctx, a.ID)
			res.Sent++
		case stop:
			// La base doit être remise en état même si ctx est annulé.
			if rerr := e.Mailbox.RetryAction(context.WithoutCancel(ctx), a.ID, a.Attempts, a.NextAt, ""); rerr != nil {
				return rerr
			}
			return fmt.Errorf("envoi des modifications: %w", err)
		case retry:
			attempts := a.Attempts + 1
			if attempts < MaxAttempts {
				e.log().Info("action à réessayer", "op", a.Op, itemKey(a), a.ItemID,
					"fault", cause, "attempts", attempts, "retry_in", backoff(attempts))
				err = e.Mailbox.RetryAction(ctx, a.ID, attempts, now.Add(backoff(attempts)).UnixMilli(), cause)
				waiting[key] = true
				break
			}
			fallthrough
		case rejected:
			e.log().Warn("action refusée, annulée localement", "op", a.Op, itemKey(a), a.ItemID,
				"fault", cause, "attempts", a.Attempts+1)
			err = e.Mailbox.FailAction(ctx, a.ID, cause, a.From, a.FolderID)
			if a.Entity == store.EntityOutgoing {
				res.Unsent++ // gardé dans la boîte d'envoi, à corriger
			} else {
				res.Rejected++
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// send envoie une action au serveur. Couleur d'un dossier : la valeur
// envoyée est celle de la base à cet instant (la dernière choisie).
func (e *Engine) send(ctx context.Context, a store.Action) error {
	if a.Entity == store.EntityTag {
		return e.sendTag(ctx, a)
	}
	if a.Entity == store.EntityOutgoing {
		return e.sendOutgoing(ctx, a)
	}
	if a.Entity == store.EntityFolder {
		color, err := localFolderColor(ctx, e.Mailbox, a.ItemID)
		if errors.Is(err, store.ErrNotFound) {
			return carbonio.ErrNotFound // dossier supprimé entre-temps
		}
		if err != nil {
			return err
		}
		return e.do(ctx, func(r Remote) error { return r.SetFolderColor(ctx, a.ItemID, color) })
	}
	target := ""
	if a.Op == store.OpMove {
		target = a.FolderID
	}
	return e.do(ctx, func(r Remote) error {
		return r.MsgAction(ctx, a.Op, []string{a.ItemID}, target)
	})
}

// sendTag envoie une action sur un tag : nom ou couleur actuels dans la
// base, ou suppression.
func (e *Engine) sendTag(ctx context.Context, a store.Action) error {
	if a.Op == store.OpDelete {
		return e.do(ctx, func(r Remote) error { return r.DeleteTag(ctx, a.ItemID) })
	}
	t, err := localTag(ctx, e.Mailbox, a.ItemID)
	if errors.Is(err, store.ErrNotFound) {
		return carbonio.ErrNotFound // tag supprimé entre-temps
	}
	if err != nil {
		return err
	}
	switch a.Op {
	case store.OpRename:
		return e.do(ctx, func(r Remote) error { return r.RenameTag(ctx, a.ItemID, t.Name) })
	case store.OpColor:
		return e.do(ctx, func(r Remote) error { return r.SetTagColor(ctx, a.ItemID, t.Color) })
	}
	return fmt.Errorf("tag : %w %q", store.ErrUnknownOp, a.Op)
}

// itemKey : clé de journal de l'élément visé (ID seulement).
func itemKey(a store.Action) string {
	switch a.Entity {
	case store.EntityFolder:
		return "folder"
	case store.EntityTag:
		return "tag"
	case store.EntityOutgoing:
		return "outgoing"
	}
	return "msg_id"
}

type verdict int

const (
	sent     verdict = iota // appliquée par le serveur
	stop                    // problème de connexion : arrêter l'envoi
	retry                   // faute passagère : réessayer plus tard
	rejected                // refus définitif
)

// classify décide du sort d'une action d'après l'erreur de l'envoi. cause est
// enregistrée en base : code de faute uniquement, aucune donnée personnelle.
func classify(a store.Action, err error) (cause string, v verdict) {
	var ce *connectError
	switch {
	case err == nil:
		return "", sent
	case errors.As(err, &ce):
		return "", stop
	case errors.Is(err, carbonio.ErrNotFound):
		if a.Op == store.OpDelete {
			return "", sent // déjà supprimé : le but est atteint
		}
		return "not_found", rejected
	case errors.Is(err, carbonio.ErrServer):
		code := carbonio.FaultCode(err)
		if transientFaults[code] {
			return code, retry
		}
		return code, rejected
	default:
		return "", stop
	}
}

// backoff : délai avant le n-ième nouvel essai (1, 2, 4… min, au plus 1 h).
func backoff(attempts int) time.Duration {
	d := time.Minute << (attempts - 1)
	if attempts > 7 || d > time.Hour {
		return time.Hour
	}
	return d
}
