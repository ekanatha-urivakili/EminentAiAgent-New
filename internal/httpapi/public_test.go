package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eminentai/eminentai-local/internal/admission"
	"github.com/eminentai/eminentai-local/internal/chat"
	"github.com/eminentai/eminentai-local/internal/config"
	"github.com/eminentai/eminentai-local/internal/redisx"
)

// publicConfig is a gateway on the internet behind a proxy, as on Railway.
func publicConfig(t *testing.T) config.Config {
	t.Setenv("PUBLIC_URL", "https://app.example.com")
	t.Setenv("SETUP_TOKEN", "invite")
	t.Setenv("OPEN_SIGNUP", "")
	t.Setenv("CLIENT_IP_HEADER", "X-Real-IP")
	return config.Load()
}

func TestPublic_HealthCheckMayUseAnyHost(t *testing.T) {
	s := NewServer(publicConfig(t), slog.New(slog.NewTextHandler(io.Discard, nil)), nil, admission.NewController(4), stubHealth{})
	for path, want := range map[string]int{"/livez": http.StatusOK, "/readyz": http.StatusMisdirectedRequest, "/": http.StatusMisdirectedRequest} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://healthcheck.railway.app"+path, nil))
		if w.Code != want {
			t.Errorf("%s got %d, want %d", path, w.Code, want)
		}
	}
}

func TestClientIP_UsesTheProxyHeaderOnlyWhenConfigured(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "http://localhost/", nil)
	r.RemoteAddr = "10.0.0.1:999"
	r.Header.Set("X-Real-IP", "203.0.113.7")
	if got := (&Server{}).clientIP(r); got != "10.0.0.1" {
		t.Errorf("without a proxy anyone can send the header, got %s", got)
	}
	behindProxy := &Server{cfg: config.Config{ClientIPHeader: "X-Real-IP"}}
	if got := behindProxy.clientIP(r); got != "203.0.113.7" {
		t.Errorf("got %s", got)
	}
	r.Header.Set("X-Real-IP", "not an address")
	if got := behindProxy.clientIP(r); got != "10.0.0.1" {
		t.Errorf("got %s", got)
	}
}

func TestPublic_EveryAccountNeedsTheToken(t *testing.T) {
	db := openTestDB(t)
	ctrl := admission.NewController(4)
	srv := NewServer(publicConfig(t), slog.New(slog.NewTextHandler(io.Discard, nil)), chat.NewManager(stubStreamer{}, ctrl, time.Minute, 16), ctrl, stubHealth{}).
		WithPersistence(db, redisx.New("", ""), nil)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	register := func(email, token string) (int, map[string]any) {
		return newClient(t, ts.URL).do("POST", "/api/auth/register", obj{"email": email, "password": "password1", "setup_token": token})
	}
	if code, _ := register("admin@example.com", "invite"); code != http.StatusCreated {
		t.Fatalf("first account got %d", code)
	}
	// The same answer for a new and a known address, so that nobody can probe for accounts.
	for _, email := range []string{"stranger@example.com", "admin@example.com"} {
		code, out := register(email, "guess")
		if code != http.StatusForbidden || !strings.Contains(out["error"].(string), "setup_token") {
			t.Errorf("%s got %d %v", email, code, out)
		}
	}
	if code, _ := register("friend@example.com", "invite"); code != http.StatusCreated {
		t.Errorf("invited account got %d", code)
	}

	resp, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"email":"friend@example.com","password":"password1"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if len(resp.Cookies()) != 1 || !resp.Cookies()[0].Secure {
		t.Errorf("the session cookie must be Secure on https: %v", resp.Cookies())
	}
}
