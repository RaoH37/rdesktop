// Package sync contient le client de synchronisation avec le serveur distant.
//
// Pour l'instant seuls les contrats existent : l'interface Client et une
// implémentation HTTP vide. Le nom du package masque le "sync" de la stdlib :
// importez-le avec un alias, par ex. `appsync "github.com/RaoH37/rdesktop/internal/sync"`.
package sync

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// ErrNotImplemented est renvoyée tant que la synchronisation n'est pas codée.
var ErrNotImplemented = errors.New("sync: non implémenté")

// Item est une modification locale en attente d'envoi (miroir de la table sync_queue).
type Item struct {
	ID        int64
	Entity    string          // type d'entité, ex. "note"
	EntityID  string          // identifiant de l'entité
	Payload   json.RawMessage // contenu sérialisé
	Status    string          // ex. "pending", "sent", "error"
	CreatedAt time.Time
}

// Change est une modification reçue du serveur.
type Change struct {
	Entity    string
	EntityID  string
	Payload   json.RawMessage
	Deleted   bool
	UpdatedAt time.Time
}

// Client décrit les opérations de synchronisation.
type Client interface {
	// Push envoie des modifications locales au serveur.
	Push(ctx context.Context, items []Item) error
	// Pull récupère les modifications serveur postérieures à since, et renvoie
	// le curseur à mémoriser (par ex. dans sync_state.last_sync).
	Pull(ctx context.Context, since time.Time) (changes []Change, next time.Time, err error)
}

// HTTPClient est l'implémentation HTTP (vide pour l'instant).
type HTTPClient struct {
	BaseURL string
	HTTP    *http.Client
}

// Vérification à la compilation que HTTPClient satisfait Client.
var _ Client = (*HTTPClient)(nil)

// NewHTTPClient crée un client avec un timeout raisonnable.
func NewHTTPClient(baseURL string) *HTTPClient {
	return &HTTPClient{
		BaseURL: baseURL,
		HTTP:    &http.Client{Timeout: 30 * time.Second},
	}
}

// Push n'est pas encore implémenté.
func (c *HTTPClient) Push(ctx context.Context, items []Item) error {
	return ErrNotImplemented
}

// Pull n'est pas encore implémenté.
func (c *HTTPClient) Pull(ctx context.Context, since time.Time) ([]Change, time.Time, error) {
	return nil, since, ErrNotImplemented
}
