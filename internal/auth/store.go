package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/kry-oss/accessboss-cli/internal/config"
)

// keyringService is the service name of the OS credential store entry (macOS Keychain,
// Secret Service on Linux) that holds the refresh token, keyed by OIDC client id.
const keyringService = "accessboss"

// session is what is persisted between runs. The short-lived access and ID tokens live in a
// 0600 file in the XDG state directory; the long-lived refresh token goes to the OS
// credential store, and only falls back to the file when no credential store is available.
type session struct {
	AccessToken  string    `json:"access_token,omitempty"`
	IDToken      string    `json:"id_token,omitempty"`
	ExpiresAt    time.Time `json:"expires_at"`
	RefreshToken string    `json:"refresh_token,omitempty"`
}

// validAt reports whether the access token is usable at t, with a minute of slack.
func (s *session) validAt(t time.Time) bool {
	return s.AccessToken != "" && t.Add(time.Minute).Before(s.ExpiresAt)
}

var unsafeFileChars = regexp.MustCompile(`[^A-Za-z0-9._-]`)

func sessionPath(clientID string) (string, error) {
	if clientID == "" {
		return "", errors.New("empty client id")
	}
	dir, err := config.StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "tokens", unsafeFileChars.ReplaceAllString(clientID, "_")+".json"), nil
}

// loadSession returns the stored session for the client. It returns an empty session, not
// an error, when nothing is stored.
func loadSession(clientID string) (*session, error) {
	p, err := sessionPath(clientID)
	if err != nil {
		return nil, err
	}
	s := &session{}
	data, err := os.ReadFile(p)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, s); err != nil {
			s = &session{} // corrupt file: start over
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	}
	if s.RefreshToken == "" {
		if rt, err := keyring.Get(keyringService, clientID); err == nil {
			s.RefreshToken = rt
		}
	}
	return s, nil
}

func saveSession(clientID string, s *session) error {
	p, err := sessionPath(clientID)
	if err != nil {
		return err
	}
	onDisk := *s
	if s.RefreshToken != "" {
		if err := keyring.Set(keyringService, clientID, s.RefreshToken); err == nil {
			onDisk.RefreshToken = ""
		} else {
			_ = keyring.Delete(keyringService, clientID) // never leave a stale token behind
		}
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(&onDisk)
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func clearSession(clientID string) error {
	p, err := sessionPath(clientID)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", p, err)
	}
	if err := keyring.Delete(keyringService, clientID); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		// No credential store available means there is nothing stored there either.
		if _, getErr := keyring.Get(keyringService, clientID); getErr == nil {
			return fmt.Errorf("remove refresh token from credential store: %w", err)
		}
	}
	return nil
}
