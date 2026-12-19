package account

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RaoH37/rdesktop/internal/applog"
	"github.com/RaoH37/rdesktop/internal/carbonio"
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
	if !validColor(color) {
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

func validColor(c string) bool {
	if hex, ok := strings.CutPrefix(c, "#"); ok {
		_, err := strconv.ParseUint(hex, 16, 32)
		return len(hex) == 6 && err == nil
	}
	n, err := strconv.Atoi(c)
	return c == "" || err == nil && n >= 1 && n <= 9
}

// ErrNeedsServer : l'action demande une connexion au serveur (pas de
// version hors ligne).
var ErrNeedsServer = errors.New("connexion au serveur nécessaire")

// MaxFolderName : longueur maximale d'un nom de dossier (limite Carbonio).
const MaxFolderName = 128

// CreateFolder crée un sous-dossier de parentID. Contrairement aux autres
// actions, il faut être en ligne : le dossier n'existe localement qu'une
// fois créé sur le serveur (son ID vient du serveur). Renvoie son ID.
func (s *Session) CreateFolder(ctx context.Context, parentID, name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", fmt.Errorf("%w : nom de dossier vide", ErrInvalidInput)
	case strings.Contains(name, "/"):
		return "", fmt.Errorf("%w : le nom ne peut pas contenir « / »", ErrInvalidInput)
	case utf8.RuneCountInString(name) > MaxFolderName:
		return "", fmt.Errorf("%w : nom de dossier trop long (%d caractères au plus)", ErrInvalidInput, MaxFolderName)
	}
	s.mu.Lock()
	engine := s.engine
	s.mu.Unlock()
	if engine == nil {
		return "", ErrNeedsServer
	}
	id, err := engine.CreateFolder(ctx, parentID, name)
	if err != nil {
		s.log().Warn("création de dossier échouée", "parent", parentID, applog.Err(err))
		if errors.Is(err, carbonio.ErrUnreachable) {
			return "", fmt.Errorf("%w: %w", ErrNeedsServer, err)
		}
		return "", err
	}
	s.log().Info("dossier créé", "folder", id, "parent", parentID)
	s.SyncNow() // compteurs et i4ms du nouveau dossier
	return id, nil
}

// MaxTagName : longueur maximale d'un nom de tag (limite Carbonio).
const MaxTagName = 128

// checkTag vérifie le nom (sans espaces autour) et la couleur d'un tag.
func checkTag(name, color string) error {
	switch {
	case name == "":
		return fmt.Errorf("%w : nom de tag vide", ErrInvalidInput)
	case utf8.RuneCountInString(name) > MaxTagName:
		return fmt.Errorf("%w : nom de tag trop long (%d caractères au plus)", ErrInvalidInput, MaxTagName)
	case !validColor(color):
		return fmt.Errorf("%w : couleur de tag", ErrInvalidInput)
	}
	return nil
}

// CreateTag crée un tag de couleur color ("#RRGGBB", "1"…"9" ou "").
// En ligne seulement, comme CreateFolder. Renvoie son ID.
func (s *Session) CreateTag(ctx context.Context, name, color string) (string, error) {
	name = strings.TrimSpace(name)
	if err := checkTag(name, color); err != nil {
		return "", err
	}
	s.mu.Lock()
	engine := s.engine
	s.mu.Unlock()
	if engine == nil {
		return "", ErrNeedsServer
	}
	id, err := engine.CreateTag(ctx, name, color)
	if err != nil {
		s.log().Warn("création de tag échouée", applog.Err(err))
		if errors.Is(err, carbonio.ErrUnreachable) {
			return "", fmt.Errorf("%w: %w", ErrNeedsServer, err)
		}
		return "", err
	}
	s.log().Info("tag créé", "tag", id)
	return id, nil
}

// UpdateTag renomme et/ou recolore un tag (même principe que les actions
// sur les messages : base locale tout de suite, envoi par la file). Seul ce
// qui change est envoyé. Un nom déjà pris par un autre tag (sans tenir compte
// de la casse) est refusé tout de suite.
func (s *Session) UpdateTag(ctx context.Context, id, name, color string) error {
	name = strings.TrimSpace(name)
	if err := checkTag(name, color); err != nil {
		return err
	}
	tags, err := appsync.LoadTags(ctx, s.Mailbox, s.Vault)
	if err != nil {
		return err
	}
	var cur *appsync.Tag
	for i, t := range tags {
		if t.ID == id {
			cur = &tags[i]
		} else if strings.EqualFold(t.Name, name) {
			return fmt.Errorf("%w : un tag porte déjà ce nom", ErrInvalidInput)
		}
	}
	if cur == nil {
		return fmt.Errorf("%w : tag introuvable", ErrInvalidInput)
	}
	var newName, newColor *string
	if name != cur.Name {
		newName = &name
	}
	if color != cur.Color {
		newColor = &color
	}
	if newName == nil && newColor == nil {
		return nil
	}
	if _, err := appsync.QueueTagUpdate(ctx, s.Mailbox, s.Vault, id, newName, newColor, time.Now()); err != nil {
		return err
	}
	s.log().Info("tag modifié", "tag", id, "rename", newName != nil, "color", newColor != nil)
	s.SyncNow()
	return nil
}

// DeleteTag supprime un tag (base locale tout de suite, envoi par la file).
func (s *Session) DeleteTag(ctx context.Context, id string) error {
	ok, err := appsync.QueueTagDelete(ctx, s.Mailbox, id, time.Now())
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w : tag introuvable", ErrInvalidInput)
	}
	s.log().Info("tag supprimé", "tag", id)
	s.SyncNow()
	return nil
}
