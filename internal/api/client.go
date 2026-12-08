// Package api talks to the accessboss server (API Gateway in front of the accessboss
// Lambda). Every request carries the client version in the User-Agent and
// X-Accessboss-Version headers so the server can evolve its API and ask old clients to
// upgrade (HTTP 426).
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/kry-oss/accessboss-cli/internal/config"
)

const (
	DiscoveryPath = "/access/discovery" // GET, unauthenticated
	ConfigPath    = "/access/config"    // GET, bearer token
	RequestPath   = "/access/response"  // POST, bearer token
	StatusPath    = "/access/status"    // GET, bearer token

	// VersionHeader carries the client version on every request.
	VersionHeader = "X-Accessboss-Version"
)

var (
	// ErrTimeout is returned when the access request takes longer than the client waits.
	ErrTimeout = errors.New("request timed out")
	// ErrUnauthorized is returned on HTTP 401: the token was rejected.
	ErrUnauthorized = errors.New("the server rejected the access token")
)

// UpgradeRequiredError is returned on HTTP 426: the server no longer supports this client.
type UpgradeRequiredError struct {
	Message string
}

func (e *UpgradeRequiredError) Error() string {
	msg := "this version of accessboss is no longer supported by the server — run: brew upgrade accessboss"
	if e.Message != "" {
		msg += " (" + e.Message + ")"
	}
	return msg
}

type Client struct {
	Server  string
	Version string
	Token   string
	HTTP    *http.Client
}

func New(server, version string) *Client {
	return &Client{Server: server, Version: version, HTTP: http.DefaultClient}
}

// WithToken returns a copy of the client that authenticates with token.
func (c *Client) WithToken(token string) *Client {
	cp := *c
	cp.Token = token
	return &cp
}

type RequestBody struct {
	Duration       string `json:"duration"`
	MessageID      string `json:"messageId"`
	Reason         string `json:"reason"`
	Requester      string `json:"requester"`
	RequesterEmail string `json:"requesterEmail"`
	Scope          string `json:"scope"`
}

type PostResult struct {
	AlreadyMember bool
	Message       string
}

type StatusResponse struct {
	User   string   `json:"user"`
	Groups []string `json:"groups"`
}

// Discover fetches the public discovery document.
func (c *Client) Discover() (*config.Discovery, error) {
	var d config.Discovery
	if err := c.getJSON(DiscoveryPath, 15*time.Second, &d); err != nil {
		return nil, fmt.Errorf("discover %s: %w", c.Server, err)
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}
	return &d, nil
}

// Config fetches the server config for the signed-in user.
func (c *Client) Config() (*config.Config, error) {
	var cfg config.Config
	if err := c.getJSON(ConfigPath, 15*time.Second, &cfg); err != nil {
		return nil, fmt.Errorf("fetch config: %w", err)
	}
	if err := cfg.Normalize(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// Status returns the caller's current groups.
func (c *Client) Status() (*StatusResponse, error) {
	var s StatusResponse
	if err := c.getJSON(StatusPath, 10*time.Second, &s); err != nil {
		return nil, fmt.Errorf("status: %w", err)
	}
	return &s, nil
}

// Request submits an access request. 200 means the user already has the access; 202 (or
// 503) means the grant was started and is being provisioned asynchronously.
func (c *Client) Request(body RequestBody) (*PostResult, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}
	resp, err := c.do(http.MethodPost, RequestPath, bytes.NewReader(data), 3*time.Minute)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, ErrTimeout
		}
		return nil, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		var result struct {
			Message string `json:"message"`
		}
		json.NewDecoder(resp.Body).Decode(&result) //nolint:errcheck
		return &PostResult{AlreadyMember: true, Message: result.Message}, nil
	case http.StatusAccepted, http.StatusServiceUnavailable:
		return &PostResult{AlreadyMember: false}, nil
	default:
		return nil, statusError(resp)
	}
}

func (c *Client) getJSON(path string, timeout time.Duration, out any) error {
	resp, err := c.do(http.MethodGet, path, nil, timeout)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return statusError(resp)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// do sends the request. The context deadline covers reading the body too; it is released
// when the body is closed.
func (c *Client) do(method, path string, body io.Reader, timeout time.Duration) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	req, err := http.NewRequestWithContext(ctx, method, c.Server+path, body)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", fmt.Sprintf("accessboss/%s (%s/%s)", c.Version, runtime.GOOS, runtime.GOARCH))
	req.Header.Set(VersionHeader, c.Version)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

func statusError(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return ErrUnauthorized
	case http.StatusUpgradeRequired:
		return &UpgradeRequiredError{Message: serverMessage(resp)}
	}
	if msg := serverMessage(resp); msg != "" {
		return fmt.Errorf("server returned HTTP %d: %s", resp.StatusCode, msg)
	}
	return fmt.Errorf("server returned HTTP %d", resp.StatusCode)
}

// serverMessage extracts {"message": "..."} from an error body, or its first line of text.
func serverMessage(resp *http.Response) string {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var m struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &m) == nil && m.Message != "" {
		return m.Message
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(data)), "\n")
	if strings.HasPrefix(line, "{") || strings.HasPrefix(line, "<") {
		return ""
	}
	return line
}
