package account

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/RaoH37/rdesktop/internal/store"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// Actions sur les messages (principe offline-first) : la base locale est
// modifiée tout de suite, l'action est mise dans la file d'envoi, puis une
// passe de synchronisation est demandée pour l'envoyer. Hors ligne, elle
// partira à la prochaine passe réussie. Si le serveur la refuse, la passe
// rétablit l'état du serveur (Status.Result.Rejected).

// MarkRead marque des messages comme lus (read) ou non lus.
func (s *Session) MarkRead(ctx context.Context, ids []string, read bool) error {
	op := store.OpRead
	if !read {
		op = store.OpUnread
	}
	return s.apply(ctx, op, ids, "")
}

// SetFlagged ajoute ou retire le suivi (drapeau) de messages.
func (s *Session) SetFlagged(ctx context.Context, ids []string, flagged bool) error {
	op := store.OpFlag
	if !flagged {
		op = store.OpUnflag
	}
	return s.apply(ctx, op, ids, "")
}

// Move déplace des messages vers le dossier folderID.
func (s *Session) Move(ctx context.Context, ids []string, folderID string) error {
	return s.apply(ctx, store.OpMove, ids, folderID)
}

// Trash met des messages à la corbeille.
func (s *Session) Trash(ctx context.Context, ids []string) error {
	return s.apply(ctx, store.OpTrash, ids, "")
}

// DeletePermanently supprime définitivement des messages, et leur .eml local.
func (s *Session) DeletePermanently(ctx context.Context, ids []string) error {
	return s.apply(ctx, store.OpDelete, ids, "")
}

func (s *Session) apply(ctx context.Context, op string, ids []string, target string) error {
	changed, err := s.Mailbox.QueueMessageAction(ctx, op, ids, target, time.Now().UnixMilli())
	if err != nil {
		return err
	}
	if op == store.OpDelete {
		for _, id := range changed {
			appsync.RemoveBody(s.Account.MailDir, id)
		}
	}
	if len(changed) > 0 {
		s.SyncNow()
	}
	return nil
}

// SetFolderColor change la couleur d'un dossier (même principe que les
// actions sur les messages) : "#RRGGBB", index "1"…"9" de la palette de
// Carbonio, ou "" pour aucune couleur.
func (s *Session) SetFolderColor(ctx context.Context, folderID, color string) error {
	if !validFolderColor(color) {
		return fmt.Errorf("%w : couleur de dossier", ErrInvalidInput)
	}
	ok, err := appsync.QueueFolderColor(ctx, s.Mailbox, s.Vault, folderID, color, time.Now())
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w : dossier introuvable", ErrInvalidInput)
	}
	s.log().Info("couleur de dossier modifiée", "folder", folderID)
	s.SyncNow()
	return nil
}

func validFolderColor(c string) bool {
	if hex, ok := strings.CutPrefix(c, "#"); ok {
		_, err := strconv.ParseUint(hex, 16, 32)
		return len(hex) == 6 && err == nil
	}
	n, err := strconv.Atoi(c)
	return c == "" || err == nil && n >= 1 && n <= 9
}
