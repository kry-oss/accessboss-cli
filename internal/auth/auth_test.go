package auth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/kry-oss/accessboss-cli/internal/config"
)

func idToken(name string) string {
	payload, _ := json.Marshal(map[string]string{"name": name, "preferred_username": "u@example.com"})
	return "h." + base64.RawURLEncoding.EncodeToString(payload) + ".s"
}

func setup(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	keyring.MockInit()
}

// tokenServer is a fake authority that answers refresh_token grants.
func tokenServer(t *testing.T, calls *[]string) config.OIDCConfig {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		*calls = append(*calls, r.Form.Get("grant_type")+":"+r.Form.Get("refresh_token"))
		if !strings.Contains(r.Form.Get("scope"), "offline_access") {
			t.Errorf("scope without offline_access: %q", r.Form.Get("scope"))
		}
		if r.Form.Get("refresh_token") == "revoked" {
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": "fresh-at", "refresh_token": "rt-2", "expires_in": 3600,
		})
	}))
	t.Cleanup(srv.Close)
	return config.OIDCConfig{ClientID: "client-1", Authority: srv.URL, APIScope: "api://x/.default"}
}

func TestRefreshTokenGoesToKeyringNotFile(t *testing.T) {
	setup(t)
	s := &session{AccessToken: "at", IDToken: idToken("A"), ExpiresAt: time.Now().Add(time.Hour), RefreshToken: "rt"}
	if err := saveSession("client-1", s); err != nil {
		t.Fatal(err)
	}
	p, _ := sessionPath("client-1")
	data, _ := os.ReadFile(p)
	if strings.Contains(string(data), `"rt"`) {
		t.Fatalf("refresh token written to file: %s", data)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	if rt, _ := keyring.Get(keyringService, "client-1"); rt != "rt" {
		t.Fatalf("keyring has %q", rt)
	}
	got, err := loadSession("client-1")
	if err != nil || got.RefreshToken != "rt" || got.AccessToken != "at" {
		t.Fatalf("load: %+v %v", got, err)
	}
}

func TestRefreshTokenFallsBackToFile(t *testing.T) {
	setup(t)
	keyring.MockInitWithError(errors.New("no credential store"))
	if err := saveSession("client-1", &session{AccessToken: "at", RefreshToken: "rt"}); err != nil {
		t.Fatal(err)
	}
	got, err := loadSession("client-1")
	if err != nil || got.RefreshToken != "rt" {
		t.Fatalf("load: %+v %v", got, err)
	}
	if err := clearSession("client-1"); err != nil {
		t.Fatalf("clear without credential store: %v", err)
	}
}

func TestGetTokenUsesValidStoredToken(t *testing.T) {
	setup(t)
	var calls []string
	cfg := tokenServer(t, &calls)
	saveSession(cfg.ClientID, &session{AccessToken: "stored", IDToken: idToken("Ada"), ExpiresAt: time.Now().Add(time.Hour), RefreshToken: "rt-1"})

	tok, claims, err := GetToken(cfg)
	if err != nil || tok != "stored" || claims.Name != "Ada" || len(calls) != 0 {
		t.Fatalf("got %q %+v %v calls=%v", tok, claims, err, calls)
	}
}

func TestGetTokenRefreshesSilently(t *testing.T) {
	setup(t)
	var calls []string
	cfg := tokenServer(t, &calls)
	saveSession(cfg.ClientID, &session{AccessToken: "old", IDToken: idToken("Ada"), ExpiresAt: time.Now().Add(-time.Minute), RefreshToken: "rt-1"})

	tok, claims, err := GetToken(cfg)
	if err != nil || tok != "fresh-at" || claims.Name != "Ada" {
		t.Fatalf("got %q %+v %v", tok, claims, err)
	}
	if strings.Join(calls, ",") != "refresh_token:rt-1" {
		t.Fatalf("calls = %v", calls)
	}
	s, _ := loadSession(cfg.ClientID)
	if s.RefreshToken != "rt-2" || s.AccessToken != "fresh-at" || !s.validAt(time.Now()) {
		t.Fatalf("rotated session not stored: %+v", s)
	}

	// The next call reuses the refreshed token without a network round trip.
	if tok, _, _ := GetToken(cfg); tok != "fresh-at" || len(calls) != 1 {
		t.Fatalf("second call: %q calls=%v", tok, calls)
	}
}

func TestExpireAccessTokenKeepsRefreshToken(t *testing.T) {
	setup(t)
	var calls []string
	cfg := tokenServer(t, &calls)
	saveSession(cfg.ClientID, &session{AccessToken: "rejected", IDToken: idToken("Ada"), ExpiresAt: time.Now().Add(time.Hour), RefreshToken: "rt-1"})

	if err := ExpireAccessToken(cfg); err != nil {
		t.Fatal(err)
	}
	if tok, _, err := GetToken(cfg); err != nil || tok != "fresh-at" {
		t.Fatalf("got %q %v", tok, err)
	}
}

func TestLogoutClearsEverything(t *testing.T) {
	setup(t)
	cfg := config.OIDCConfig{ClientID: "client-1"}
	saveSession(cfg.ClientID, &session{AccessToken: "at", RefreshToken: "rt"})
	if err := Logout(cfg); err != nil {
		t.Fatal(err)
	}
	s, err := loadSession(cfg.ClientID)
	if err != nil || s.AccessToken != "" || s.RefreshToken != "" {
		t.Fatalf("after logout: %+v %v", s, err)
	}
}

func TestBuildAuthURL(t *testing.T) {
	cfg := config.OIDCConfig{ClientID: "c", TenantID: "t", APIScope: "api://c/.default"}
	got := buildAuthURL(cfg, "ch", "http://localhost:1", "s")
	if !strings.HasPrefix(got, "https://login.microsoftonline.com/t/oauth2/v2.0/authorize?") || !strings.Contains(got, "offline_access") {
		t.Fatalf("default authority: %s", got)
	}
	cfg.Authority = "https://idp.example.com/x/"
	if got := buildAuthURL(cfg, "ch", "http://localhost:1", "s"); !strings.HasPrefix(got, "https://idp.example.com/x/oauth2/v2.0/authorize?") {
		t.Fatalf("custom authority: %s", got)
	}
}

func TestSessionPathIsSafe(t *testing.T) {
	setup(t)
	p, err := sessionPath("../../etc/x")
	if err != nil || filepath.Dir(p) != filepath.Join(os.Getenv("XDG_STATE_HOME"), "accessboss", "tokens") {
		t.Fatalf("unsafe path %q %v", p, err)
	}
	if _, err := sessionPath(""); err == nil {
		t.Fatal("empty client id should fail")
	}
}
