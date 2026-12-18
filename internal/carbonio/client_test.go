package carbonio

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fakeServer répond à AuthRequest comme un serveur Carbonio (SOAP en JSON).
func fakeServer(t *testing.T, status int, body string) (*httptest.Server, *map[string]any) {
	t.Helper()
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var env struct {
			Body map[string]map[string]any
		}
		json.Unmarshal(raw, &env)
		got = env.Body["AuthRequest"]
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func TestLoginOK(t *testing.T) {
	srv, got := fakeServer(t, 200,
		`{"Body":{"AuthResponse":{"authToken":[{"_content":"tok123"}],"lifetime":3600000}}}`)

	c := &Client{HTTP: srv.Client()}
	tok, err := c.Login(context.Background(), srv.URL+"/service/soap", "alice@example.test", "pw")
	if err != nil {
		t.Fatal(err)
	}
	if tok.Raw != "tok123" {
		t.Fatalf("token = %q", tok.Raw)
	}
	if d := time.Until(tok.ExpiresAt); d < 59*time.Minute || d > 61*time.Minute {
		t.Fatalf("expiration dans %v, attendu ~1h", d)
	}
	account, _ := (*got)["account"].(map[string]any)
	if account["_content"] != "alice@example.test" || (*got)["password"] != "pw" {
		t.Fatalf("requête envoyée = %v", *got)
	}
}

func TestLoginErrors(t *testing.T) {
	fault := `{"Body":{"Fault":{"Code":{"Value":"soap:Sender"},"Reason":{"Text":"authentication failed"},` +
		`"Detail":{"Error":{"Code":"account.AUTH_FAILED","_jsns":"urn:zimbra"}}}}}`

	for name, tc := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"mauvais mot de passe": {500, fault, ErrBadCredentials},
		"pas de token":         {200, `{"Body":{"AuthResponse":{"lifetime":0}}}`, ErrNoToken},
		"mauvaise URL":         {404, `not found`, ErrUnreachable},
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := fakeServer(t, tc.status, tc.body)
			_, err := (&Client{HTTP: srv.Client()}).Login(context.Background(), srv.URL+"/service/soap", "a@example.test", "x")
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, attendu %v", err, tc.want)
			}
		})
	}

	t.Run("serveur éteint", func(t *testing.T) {
		srv, _ := fakeServer(t, 200, "")
		url := srv.URL
		srv.Close()
		_, err := (&Client{Timeout: 2 * time.Second}).Login(context.Background(), url+"/service/soap", "a@example.test", "x")
		if !errors.Is(err, ErrUnreachable) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestMapErrorKeepsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := mapError(ctx, errors.New("x")); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}
