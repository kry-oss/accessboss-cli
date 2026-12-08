// Package config holds the two halves of the accessboss configuration:
//
//   - Settings: the only thing stored locally — the accessboss server URL, written by
//     `accessboss setup <url>` to $XDG_CONFIG_HOME/accessboss/config.yaml.
//   - Discovery and Config: served by that server. Discovery is public and carries what is
//     needed to sign in; Config requires a token and carries scopes and Boundary settings.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// ServerEnv overrides the configured server URL, e.g. to try a test deployment.
const ServerEnv = "ACCESSBOSS_SERVER"

// DefaultGroupPrefix is prepended to a scope name to get the group the status endpoint
// reports once access is active, unless the server config sets group_prefix.
const DefaultGroupPrefix = "AWS_SSO_"

// ErrNotSetUp is returned by LoadSettings when no server is configured.
var ErrNotSetUp = errors.New("accessboss is not set up — run: accessboss setup <server-url>")

// Settings is the local configuration file.
type Settings struct {
	Server string `yaml:"server"`
}

// Dir returns $XDG_CONFIG_HOME/accessboss, falling back to ~/.config/accessboss.
func Dir() (string, error) {
	return xdgDir("XDG_CONFIG_HOME", ".config")
}

// StateDir returns $XDG_STATE_HOME/accessboss, falling back to ~/.local/state/accessboss.
func StateDir() (string, error) {
	return xdgDir("XDG_STATE_HOME", filepath.Join(".local", "state"))
}

func xdgDir(env, homeRel string) (string, error) {
	base := os.Getenv(env)
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("locate home directory: %w", err)
		}
		base = filepath.Join(home, homeRel)
	}
	return filepath.Join(base, "accessboss"), nil
}

// SettingsPath returns the path of the local settings file.
func SettingsPath() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.yaml"), nil
}

// LoadSettings returns the local settings, with ServerEnv taking precedence over the file.
func LoadSettings() (*Settings, error) {
	if v := os.Getenv(ServerEnv); v != "" {
		server, err := NormalizeServer(v)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ServerEnv, err)
		}
		return &Settings{Server: server}, nil
	}
	p, err := SettingsPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotSetUp
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", p, err)
	}
	var s Settings
	if err := yaml.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse %s: %w", p, err)
	}
	if s.Server == "" {
		return nil, ErrNotSetUp
	}
	if s.Server, err = NormalizeServer(s.Server); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	return &s, nil
}

// SaveSettings writes the local settings file and returns its path.
func SaveSettings(s *Settings) (string, error) {
	p, err := SettingsPath()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", err
	}
	data, err := yaml.Marshal(s)
	if err != nil {
		return "", err
	}
	return p, os.WriteFile(p, data, 0o600)
}

// NormalizeServer checks that raw is an https URL and strips any trailing slash.
func NormalizeServer(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("invalid server URL %q: %w", raw, err)
	}
	if u.Scheme != "https" || u.Host == "" {
		return "", fmt.Errorf("server URL must be https://<host>[/path], got %q", raw)
	}
	u.RawQuery, u.Fragment = "", ""
	return strings.TrimRight(u.String(), "/"), nil
}

// Discovery is served without authentication and tells the CLI how to sign in.
type Discovery struct {
	OIDC OIDCConfig `json:"oidc"`
}

type OIDCConfig struct {
	ClientID string `json:"client_id"`
	TenantID string `json:"tenant_id"`
	APIScope string `json:"api_scope"`
	// Authority is the OAuth 2.0 authority base URL. Defaults to
	// https://login.microsoftonline.com/<tenant_id>.
	Authority string `json:"authority,omitempty"`
}

// AuthorityURL returns the configured authority, or the Entra ID authority for the tenant.
func (o OIDCConfig) AuthorityURL() string {
	if o.Authority != "" {
		return strings.TrimRight(o.Authority, "/")
	}
	return "https://login.microsoftonline.com/" + o.TenantID
}

// Validate checks the discovery document has what the sign-in flow needs.
func (d *Discovery) Validate() error {
	var missing []string
	if d.OIDC.ClientID == "" {
		missing = append(missing, "oidc.client_id")
	}
	if d.OIDC.APIScope == "" {
		missing = append(missing, "oidc.api_scope")
	}
	if d.OIDC.TenantID == "" && d.OIDC.Authority == "" {
		missing = append(missing, "oidc.tenant_id (or oidc.authority)")
	}
	if len(missing) > 0 {
		return fmt.Errorf("discovery document is missing: %s", strings.Join(missing, ", "))
	}
	return nil
}

// Config is served to signed-in users.
type Config struct {
	// GroupPrefix is prepended to the scope name to get the group to wait for.
	GroupPrefix string `json:"group_prefix,omitempty"`
	// SupportHint, when set, is appended to timeout errors, e.g. where to ask for help.
	SupportHint string               `json:"support_hint,omitempty"`
	Boundary    BoundaryServerConfig `json:"boundary"`
	Scopes      map[string]Scope     `json:"scopes"`
}

type BoundaryServerConfig struct {
	Addr         string `json:"addr"`
	AuthMethodID string `json:"auth_method_id"`
	ScopeID      string `json:"scope_id"`
}

type Scope struct {
	Description string          `json:"description"`
	Boundary    *BoundaryTarget `json:"boundary,omitempty"`
}

func (s Scope) IsDatabase() bool {
	return s.Boundary != nil
}

type BoundaryTarget struct {
	TargetName string `json:"target_name"`
	ScopeID    string `json:"scope_id"`
}

// GroupName returns the group the status endpoint reports once the scope is active.
func (c *Config) GroupName(scope string) string {
	return c.GroupPrefix + scope
}

// WithSupportHint appends the configured support hint to msg, if there is one.
func (c *Config) WithSupportHint(msg string) string {
	if c.SupportHint == "" {
		return msg
	}
	return msg + " — " + c.SupportHint
}

// Normalize fills in defaults and validates the config.
func (c *Config) Normalize() error {
	if c.GroupPrefix == "" {
		c.GroupPrefix = DefaultGroupPrefix
	}
	var missing []string
	require := func(name, value string) {
		if strings.TrimSpace(value) == "" {
			missing = append(missing, name)
		}
	}
	hasDatabase := false
	for name, s := range c.Scopes {
		if s.IsDatabase() {
			hasDatabase = true
			require("scopes."+name+".boundary.target_name", s.Boundary.TargetName)
			require("scopes."+name+".boundary.scope_id", s.Boundary.ScopeID)
		}
	}
	if hasDatabase {
		require("boundary.addr", c.Boundary.Addr)
		require("boundary.auth_method_id", c.Boundary.AuthMethodID)
		require("boundary.scope_id", c.Boundary.ScopeID)
	}
	if len(missing) > 0 {
		return fmt.Errorf("server config is missing: %s", strings.Join(missing, ", "))
	}
	if len(c.Scopes) == 0 {
		return errors.New("server config has no scopes")
	}
	return nil
}
