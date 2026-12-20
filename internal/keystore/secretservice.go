//go:build linux || freebsd || openbsd || netbsd

package keystore

import (
	"errors"
	"fmt"
	"time"

	"github.com/godbus/dbus/v5"
)

// System renvoie le trousseau du système : ici le Secret Service (D-Bus).
// dir n'est pas utilisé.
func System(dir string) Store { return secretService{} }

// API Secret Service : https://specifications.freedesktop.org/secret-service/
const (
	ssDest       = "org.freedesktop.secrets"
	ssPath       = dbus.ObjectPath("/org/freedesktop/secrets")
	ssService    = "org.freedesktop.Secret.Service"
	ssCollection = "org.freedesktop.Secret.Collection"
	ssItem       = "org.freedesktop.Secret.Item"
	ssPrompt     = "org.freedesktop.Secret.Prompt"
	ssSession    = "org.freedesktop.Secret.Session"
	noPrompt     = dbus.ObjectPath("/")
	// promptTimeout : temps laissé à l'utilisateur pour déverrouiller son
	// trousseau quand le système le lui demande.
	promptTimeout = 2 * time.Minute
)

// ssSecret : structure Secret de l'API (signature (oayays)).
type ssSecret struct {
	Session     dbus.ObjectPath
	Parameters  []byte
	Value       []byte
	ContentType string
}

type secretService struct{}

// client : connexion au bus de session et session Secret Service « plain »
// (le secret passe en clair sur le bus de la session de l'utilisateur, comme
// avec libsecret par défaut).
type ssClient struct {
	conn    *dbus.Conn
	session dbus.ObjectPath
}

func openClient() (*ssClient, error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	var out dbus.Variant
	var session dbus.ObjectPath
	if err := conn.Object(ssDest, ssPath).Call(ssService+".OpenSession", 0, "plain", dbus.MakeVariant("")).
		Store(&out, &session); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return &ssClient{conn: conn, session: session}, nil
}

// close ferme la session ; la connexion au bus, partagée, reste ouverte.
func (c *ssClient) close() {
	c.conn.Object(ssDest, c.session).Call(ssSession+".Close", 0)
}

func attributes(name string) map[string]string {
	return map[string]string{"application": Service, "name": name}
}

// find renvoie l'élément name (déverrouillé au besoin), "" s'il n'existe pas.
func (c *ssClient) find(name string) (dbus.ObjectPath, error) {
	var unlocked, locked []dbus.ObjectPath
	if err := c.conn.Object(ssDest, ssPath).Call(ssService+".SearchItems", 0, attributes(name)).
		Store(&unlocked, &locked); err != nil {
		return "", err
	}
	if len(unlocked) > 0 {
		return unlocked[0], nil
	}
	if len(locked) == 0 {
		return "", nil
	}
	if err := c.unlock(locked[:1]); err != nil {
		return "", err
	}
	return locked[0], nil
}

// unlock déverrouille des éléments ou une collection ; le système peut
// demander le mot de passe du trousseau à l'utilisateur.
func (c *ssClient) unlock(paths []dbus.ObjectPath) error {
	var done []dbus.ObjectPath
	var prompt dbus.ObjectPath
	if err := c.conn.Object(ssDest, ssPath).Call(ssService+".Unlock", 0, paths).Store(&done, &prompt); err != nil {
		return err
	}
	return c.prompt(prompt)
}

// prompt attend la fin d'une demande du système à l'utilisateur.
func (c *ssClient) prompt(p dbus.ObjectPath) error {
	if p == noPrompt || p == "" {
		return nil
	}
	opts := []dbus.MatchOption{dbus.WithMatchObjectPath(p), dbus.WithMatchInterface(ssPrompt), dbus.WithMatchMember("Completed")}
	if err := c.conn.AddMatchSignal(opts...); err != nil {
		return err
	}
	defer c.conn.RemoveMatchSignal(opts...)
	ch := make(chan *dbus.Signal, 4)
	c.conn.Signal(ch)
	defer c.conn.RemoveSignal(ch)
	if err := c.conn.Object(ssDest, p).Call(ssPrompt+".Prompt", 0, "").Err; err != nil {
		return err
	}
	timeout := time.After(promptTimeout)
	for {
		select {
		case sig := <-ch:
			if sig == nil || sig.Path != p {
				continue
			}
			if len(sig.Body) > 0 {
				if dismissed, ok := sig.Body[0].(bool); ok && dismissed {
					return fmt.Errorf("%w: demande refusée", ErrUnavailable)
				}
			}
			return nil
		case <-timeout:
			return fmt.Errorf("%w: pas de réponse à la demande du trousseau", ErrUnavailable)
		}
	}
}

// collection : trousseau par défaut, déverrouillé.
func (c *ssClient) collection() (dbus.ObjectPath, error) {
	var coll dbus.ObjectPath
	if err := c.conn.Object(ssDest, ssPath).Call(ssService+".ReadAlias", 0, "default").Store(&coll); err != nil {
		return "", err
	}
	if coll == noPrompt || coll == "" {
		return "", fmt.Errorf("%w: aucun trousseau par défaut", ErrUnavailable)
	}
	return coll, c.unlock([]dbus.ObjectPath{coll})
}

func (secretService) Get(name string) ([]byte, error) {
	c, err := openClient()
	if err != nil {
		return nil, err
	}
	defer c.close()
	item, err := c.find(name)
	if err != nil {
		return nil, wrap(err)
	}
	if item == "" {
		return nil, ErrNotFound
	}
	var s ssSecret
	if err := c.conn.Object(ssDest, item).Call(ssItem+".GetSecret", 0, c.session).Store(&s); err != nil {
		return nil, wrap(err)
	}
	return s.Value, nil
}

func (secretService) Set(name string, secret []byte) error {
	c, err := openClient()
	if err != nil {
		return err
	}
	defer c.close()
	coll, err := c.collection()
	if err != nil {
		return wrap(err)
	}
	props := map[string]dbus.Variant{
		"org.freedesktop.Secret.Item.Label":      dbus.MakeVariant("rdesktop (" + name + ")"),
		"org.freedesktop.Secret.Item.Attributes": dbus.MakeVariant(attributes(name)),
	}
	s := ssSecret{Session: c.session, Parameters: []byte{}, Value: secret, ContentType: "application/octet-stream"}
	var item, prompt dbus.ObjectPath
	if err := c.conn.Object(ssDest, coll).Call(ssCollection+".CreateItem", 0, props, s, true).
		Store(&item, &prompt); err != nil {
		return wrap(err)
	}
	return wrap(c.prompt(prompt))
}

func (secretService) Delete(name string) error {
	c, err := openClient()
	if err != nil {
		return err
	}
	defer c.close()
	item, err := c.find(name)
	if err != nil || item == "" {
		return wrap(err)
	}
	var prompt dbus.ObjectPath
	if err := c.conn.Object(ssDest, item).Call(ssItem+".Delete", 0).Store(&prompt); err != nil {
		return wrap(err)
	}
	return wrap(c.prompt(prompt))
}

// wrap : une erreur D-Bus devient ErrUnavailable (pas de détail en clair
// vers l'utilisateur ni le journal).
func wrap(err error) error {
	if err == nil || errors.Is(err, ErrUnavailable) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}
