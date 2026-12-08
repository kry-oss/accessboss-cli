package auth

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/kry-oss/accessboss-cli/internal/config"
)

type tokenResponse struct {
	AccessToken      string `json:"access_token"`
	IDToken          string `json:"id_token"`
	RefreshToken     string `json:"refresh_token"`
	ExpiresIn        int    `json:"expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

// now is replaced in tests.
var now = time.Now

func scopes(cfg config.OIDCConfig) string {
	return "openid profile email offline_access " + cfg.APIScope
}

// GetToken returns a valid access token and the user's claims. It uses the stored access
// token while it is valid, then silently redeems the stored refresh token, and only opens
// the browser when neither works.
func GetToken(cfg config.OIDCConfig) (string, *Claims, error) {
	s, err := loadSession(cfg.ClientID)
	if err != nil {
		s = &session{}
	}

	if s.validAt(now()) {
		if claims, err := parseClaims(s.IDToken); err == nil {
			return s.AccessToken, claims, nil
		}
	}

	if s.RefreshToken != "" {
		if tr, err := refresh(cfg, s.RefreshToken); err == nil {
			if token, claims, err := store(cfg, s, tr); err == nil {
				return token, claims, nil
			}
		}
	}

	tr, err := pkceFlow(cfg)
	if err != nil {
		return "", nil, err
	}
	return store(cfg, &session{}, tr)
}

// store merges a token response into the session, persists it and returns the access
// token and claims. A refresh response may omit the ID or refresh token; the previous ones
// are kept in that case.
func store(cfg config.OIDCConfig, s *session, tr *tokenResponse) (string, *Claims, error) {
	next := *s
	next.AccessToken = tr.AccessToken
	next.ExpiresAt = now().Add(time.Duration(tr.ExpiresIn) * time.Second)
	if tr.IDToken != "" {
		next.IDToken = tr.IDToken
	}
	if tr.RefreshToken != "" {
		next.RefreshToken = tr.RefreshToken
	}
	claims, err := parseClaims(next.IDToken)
	if err != nil {
		return "", nil, err
	}
	_ = saveSession(cfg.ClientID, &next) // a failed save only costs a sign-in next time
	return next.AccessToken, claims, nil
}

// ExpireAccessToken drops the stored access token but keeps the refresh token, so the next
// GetToken fetches a fresh access token. Use it when the server rejects a token.
func ExpireAccessToken(cfg config.OIDCConfig) error {
	s, err := loadSession(cfg.ClientID)
	if err != nil {
		return err
	}
	s.AccessToken, s.ExpiresAt = "", time.Time{}
	return saveSession(cfg.ClientID, s)
}

// Logout removes every stored token for the client.
func Logout(cfg config.OIDCConfig) error {
	return clearSession(cfg.ClientID)
}

func refresh(cfg config.OIDCConfig, refreshToken string) (*tokenResponse, error) {
	return postToken(cfg, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {cfg.ClientID},
		"refresh_token": {refreshToken},
		"scope":         {scopes(cfg)},
	})
}

func postToken(cfg config.OIDCConfig, form url.Values) (*tokenResponse, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.PostForm(cfg.AuthorityURL()+"/oauth2/v2.0/token", form)
	if err != nil {
		return nil, fmt.Errorf("token request: %w", err)
	}
	defer resp.Body.Close()

	var tr tokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return nil, fmt.Errorf("decode token response: %w", err)
	}
	if tr.Error != "" {
		return nil, fmt.Errorf("%s", friendlyAuthError(tr.Error, tr.ErrorDescription))
	}
	if tr.AccessToken == "" {
		return nil, fmt.Errorf("token response without access token (HTTP %d)", resp.StatusCode)
	}
	return &tr, nil
}
