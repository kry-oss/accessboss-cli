package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newServer(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	c := New(srv.URL, "1.2.3")
	c.HTTP = srv.Client()
	return c
}

func TestVersionSentOnEveryCall(t *testing.T) {
	var seen []string
	c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(VersionHeader) != "1.2.3" || !strings.HasPrefix(r.UserAgent(), "accessboss/1.2.3 ") {
			t.Errorf("%s %s: version header %q, UA %q", r.Method, r.URL.Path, r.Header.Get(VersionHeader), r.UserAgent())
		}
		seen = append(seen, r.Method+" "+r.URL.Path+" auth="+r.Header.Get("Authorization"))
		switch r.URL.Path {
		case DiscoveryPath:
			w.Write([]byte(`{"oidc":{"client_id":"c","tenant_id":"t","api_scope":"api://c/.default"}}`))
		case ConfigPath:
			w.Write([]byte(`{"support_hint":"ask","scopes":{"s3":{"description":"S3"}}}`))
		case StatusPath:
			w.Write([]byte(`{"user":"u","groups":["AWS_SSO_s3"]}`))
		case RequestPath:
			var body RequestBody
			json.NewDecoder(r.Body).Decode(&body)
			if body.Scope != "s3" {
				t.Errorf("scope = %q", body.Scope)
			}
			w.WriteHeader(http.StatusAccepted)
		}
	})

	d, err := c.Discover()
	if err != nil || d.OIDC.ClientID != "c" {
		t.Fatalf("discover: %+v %v", d, err)
	}
	a := c.WithToken("tok")
	cfg, err := a.Config()
	if err != nil || cfg.GroupPrefix != "AWS_SSO_" || cfg.SupportHint != "ask" {
		t.Fatalf("config: %+v %v", cfg, err)
	}
	if s, err := a.Status(); err != nil || s.Groups[0] != "AWS_SSO_s3" {
		t.Fatalf("status: %+v %v", s, err)
	}
	if r, err := a.Request(RequestBody{Scope: "s3"}); err != nil || r.AlreadyMember {
		t.Fatalf("request: %+v %v", r, err)
	}
	want := []string{
		"GET /access/discovery auth=",
		"GET /access/config auth=Bearer tok",
		"GET /access/status auth=Bearer tok",
		"POST /access/response auth=Bearer tok",
	}
	if strings.Join(seen, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s", strings.Join(seen, "\n"))
	}
}

func TestErrors(t *testing.T) {
	status := 0
	body := ""
	c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write([]byte(body))
	}).WithToken("tok")

	status = http.StatusUnauthorized
	if _, err := c.Config(); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("401: %v", err)
	}

	status, body = http.StatusUpgradeRequired, `{"message":"need >= 2.0.0"}`
	_, err := c.Config()
	var up *UpgradeRequiredError
	if !errors.As(err, &up) || up.Message != "need >= 2.0.0" || !strings.Contains(err.Error(), "brew upgrade") {
		t.Errorf("426: %v", err)
	}
	if _, err := c.Request(RequestBody{}); !errors.As(err, &up) {
		t.Errorf("426 on request: %v", err)
	}

	status, body = http.StatusOK, `{"message":"already a member"}`
	if r, err := c.Request(RequestBody{}); err != nil || !r.AlreadyMember || r.Message != "already a member" {
		t.Errorf("200: %+v %v", r, err)
	}

	status, body = http.StatusInternalServerError, "boom"
	if _, err := c.Request(RequestBody{}); err == nil || !strings.Contains(err.Error(), "HTTP 500: boom") {
		t.Errorf("500: %v", err)
	}

	status, body = http.StatusOK, `{"oidc":{}}`
	if _, err := c.Discover(); err == nil || !strings.Contains(err.Error(), "client_id") {
		t.Errorf("invalid discovery: %v", err)
	}
}
