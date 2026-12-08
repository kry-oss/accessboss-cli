# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Overview

`accessboss` is a Go CLI for requesting just-in-time access: it signs the user in with OIDC (Entra ID) on start, the user picks a scope, a duration and a reason, and the CLI calls the accessboss server (an AWS Lambda behind API Gateway, in the separate `accessboss` repo), waits until the grant is active, and for database scopes fetches ephemeral credentials through HashiCorp Boundary. It is distributed via Homebrew from `kry-oss/homebrew-tap`.

The repo is public only so Homebrew installs and update checks need no token; it is not meant to be generic. Still, never commit deployment values (endpoints, tenant/client ids, Boundary ids, scope names): the only local setting is the server URL (`accessboss setup <url>`), and everything else is served by `/access/discovery` and `/access/config`. The README documents that API.

## Commands

```bash
go build -o accessboss .   # build binary
go build ./...             # verify all packages compile
go vet ./...               # lint
go test ./...              # run all tests
```

## Architecture

```
accessboss-cli/
├── main.go                      # entry point; declares version (overridden by GoReleaser)
├── cmd/
│   ├── root.go                  # main interactive flow; connect(): discovery → sign-in → server config
│   ├── setup.go                 # `setup <url>` (check discovery, save server; no sign-in) and `logout`
│   └── update.go                # fetchLatestVersion() — polls GitHub releases API
├── internal/
│   ├── api/
│   │   └── client.go            # server client: discovery, config, request, status; sends version headers
│   ├── auth/
│   │   ├── oidc.go              # GetToken(): stored token → refresh token → pkceFlow()
│   │   ├── pkce.go              # PKCE browser flow: local HTTP server, opens browser
│   │   ├── store.go             # refresh token in OS keychain; access/ID token in XDG state dir (0600)
│   │   └── claims.go            # parseClaims(): extracts name+email from ID token JWT
│   ├── boundary/
│   │   └── client.go            # GetCredentials(): re-authenticates, retries until target visible
│   ├── config/
│   │   └── config.go            # local Settings (server URL, $ACCESSBOSS_SERVER) + served Discovery/Config types
│   ├── notify/
│   │   └── notify.go            # desktop notifications
│   └── tui/
│       ├── picker.go            # full-screen scope picker with type-to-filter
│       ├── duration.go          # inline duration picker (1h / 4h / 24h)
│       └── spinner.go           # animated braille spinner for blocking calls
├── .github/workflows/
│   ├── ci.yml                   # vet + build + test on push/PR to main
│   └── release.yml              # GoReleaser on v* tags → GitHub release + Homebrew tap
└── .goreleaser.yaml             # multi-platform builds (darwin/linux, amd64/arm64)
```

## Key Patterns

- **Served config:** `GET /access/discovery` (public) gives OIDC parameters; `GET /access/config` (bearer) gives scopes, Boundary settings, `group_prefix` (default `AWS_SSO_`) and `support_hint`. On `401` the client expires the access token and retries once.
- **Client versioning:** every request sends `X-Accessboss-Version` and `User-Agent: accessboss/<version>`; `426` from the server becomes an "upgrade" error.
- **Version injection:** GoReleaser sets `-X main.version={{.Version}}`; defaults to `"dev"` so the update check is skipped locally.
- **Update notification:** `PickScope()` receives `fetchLatestVersion` as a callback, fires it in `Init()` as a `tea.Cmd`, and renders the result as a yellow footer inside the picker.
- **Auth:** sign-in happens at startup. `GetToken` reuses a valid access token, otherwise redeems the refresh token (`offline_access`), otherwise runs PKCE (`net.Listen("tcp", "127.0.0.1:0")`, opens the browser). The refresh token goes to the OS keychain via `zalando/go-keyring` (macOS limits an item to ~2.9 KB, so only the refresh token goes there) and falls back to the state file when no keychain exists. Tokens are keyed by client id.
- **Async Lambda:** `POST /access/response` returns 200 (already a member) or 202 (newly granted, sync running in background). On 202, `cmd/root.go` polls `GET /access/status` every 5 seconds until `<group_prefix><scope>` appears in the `groups` array (up to 5 minutes).
- **Boundary re-auth:** always re-authenticates before `authorize-session` to pick up freshly granted group memberships. Uses `boundary targets list` to confirm access before attempting `authorize-session`; retries with fresh auth every 30 seconds for up to 3 minutes.

## Release

Tag with `vX.Y.Z` to trigger the release workflow. GoReleaser builds for darwin/linux × amd64/arm64, publishes to GitHub Releases, and pushes a formula to `Formula/` in `kry-oss/homebrew-tap` with a short-lived token from the kry-oss tap GitHub App (org variable `HOMEBREW_TAP_APP_ID`, org secret `HOMEBREW_TAP_APP_PRIVATE_KEY`).
