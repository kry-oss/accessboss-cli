package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolate(t *testing.T) string {
	t.Helper()
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("HOME", t.TempDir())
	t.Setenv(ServerEnv, "")
	return xdg
}

func TestLoadSettingsNotSetUp(t *testing.T) {
	isolate(t)
	if _, err := LoadSettings(); err != ErrNotSetUp {
		t.Fatalf("want ErrNotSetUp, got %v", err)
	}
}

func TestSaveAndLoadSettings(t *testing.T) {
	xdg := isolate(t)
	p, err := SaveSettings(&Settings{Server: "https://access.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(xdg, "accessboss", "config.yaml"); p != want {
		t.Fatalf("path = %s, want %s", p, want)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", fi.Mode().Perm())
	}
	s, err := LoadSettings()
	if err != nil || s.Server != "https://access.example.com" {
		t.Fatalf("got %+v, %v", s, err)
	}

	t.Setenv(ServerEnv, "https://test.example.com/")
	s, err = LoadSettings()
	if err != nil || s.Server != "https://test.example.com" {
		t.Fatalf("env override: got %+v, %v", s, err)
	}
}

func TestSettingsHomeFallback(t *testing.T) {
	isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	p, err := SettingsPath()
	if err != nil || p != filepath.Join(home, ".config", "accessboss", "config.yaml") {
		t.Fatalf("got %s, %v", p, err)
	}
	t.Setenv("XDG_STATE_HOME", "")
	d, err := StateDir()
	if err != nil || d != filepath.Join(home, ".local", "state", "accessboss") {
		t.Fatalf("state dir %s, %v", d, err)
	}
}

func TestNormalizeServer(t *testing.T) {
	good := map[string]string{
		"https://a.example.com":        "https://a.example.com",
		" https://a.example.com/ ":     "https://a.example.com",
		"https://a.example.com/prod/":  "https://a.example.com/prod",
		"https://a.example.com/?x=1#y": "https://a.example.com",
	}
	for in, want := range good {
		if got, err := NormalizeServer(in); err != nil || got != want {
			t.Errorf("NormalizeServer(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"http://a.example.com", "a.example.com", "https://", ""} {
		if _, err := NormalizeServer(in); err == nil {
			t.Errorf("NormalizeServer(%q) should fail", in)
		}
	}
}

func TestDiscoveryValidate(t *testing.T) {
	d := Discovery{OIDC: OIDCConfig{ClientID: "c", TenantID: "t", APIScope: "api://c/.default"}}
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := d.OIDC.AuthorityURL(); got != "https://login.microsoftonline.com/t" {
		t.Errorf("authority = %s", got)
	}
	d.OIDC.TenantID, d.OIDC.Authority = "", "https://idp.example.com/x/"
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := d.OIDC.AuthorityURL(); got != "https://idp.example.com/x" {
		t.Errorf("authority = %s", got)
	}
	d.OIDC = OIDCConfig{}
	err := d.Validate()
	for _, f := range []string{"client_id", "api_scope", "tenant_id"} {
		if err == nil || !strings.Contains(err.Error(), f) {
			t.Errorf("want error naming %s, got %v", f, err)
		}
	}
}

func TestConfigNormalize(t *testing.T) {
	c := Config{Scopes: map[string]Scope{"s3": {Description: "S3"}}}
	if err := c.Normalize(); err != nil {
		t.Fatal(err)
	}
	if c.GroupName("s3") != "AWS_SSO_s3" {
		t.Errorf("group = %s", c.GroupName("s3"))
	}
	if c.WithSupportHint("x") != "x" {
		t.Errorf("hint without support_hint")
	}
	c.GroupPrefix, c.SupportHint = "ACCESS_", "ask in #help"
	if err := c.Normalize(); err != nil {
		t.Fatal(err)
	}
	if c.GroupName("s3") != "ACCESS_s3" || c.WithSupportHint("x") != "x — ask in #help" {
		t.Errorf("overrides not applied: %s / %s", c.GroupName("s3"), c.WithSupportHint("x"))
	}
}

func TestConfigNormalizeErrors(t *testing.T) {
	if err := (&Config{}).Normalize(); err == nil || !strings.Contains(err.Error(), "no scopes") {
		t.Errorf("want no scopes error, got %v", err)
	}
	c := Config{Scopes: map[string]Scope{"db": {Description: "DB", Boundary: &BoundaryTarget{TargetName: "t", ScopeID: "p"}}}}
	if err := c.Normalize(); err == nil || !strings.Contains(err.Error(), "boundary.addr") {
		t.Errorf("want boundary error, got %v", err)
	}
}
