# accessboss

A terminal client for just-in-time access requests: pick a scope, choose a duration, give a
reason, and accessboss requests the access, waits until it is active and — for database
scopes — hands you short-lived credentials from [HashiCorp Boundary](https://www.boundaryproject.io/).

accessboss is a client for Kry's internal access-request service. It is public so it can be
installed and updated with Homebrew without a GitHub token; it is not useful without an
accessboss server (see [Server API](#server-api)).

## Installation

### Homebrew (macOS and Linux)

```bash
brew install kry-oss/tap/accessboss
```

Upgrade with `brew upgrade accessboss`. No GitHub token is needed.

### Release tarball

Download the archive for your platform from the
[releases page](https://github.com/kry-oss/accessboss-cli/releases), verify it against
`checksums.txt`, and put the binary on your `PATH`:

```bash
curl -LO https://github.com/kry-oss/accessboss-cli/releases/latest/download/accessboss-cli_linux_amd64.tar.gz
tar xzf accessboss-cli_linux_amd64.tar.gz
sudo mv accessboss /usr/local/bin/
```

Archives are published for `darwin` and `linux` on `amd64` and `arm64`.

### From source

```bash
go install github.com/kry-oss/accessboss-cli@latest
```

The binary is installed as `accessboss-cli`; rename it if you like. Builds from source
report version `dev` and skip the update check.

### Windows (via WSL)

Install [WSL](https://learn.microsoft.com/en-us/windows/wsl/install), then use the Linux
tarball or Homebrew on Linux. The browser does not open automatically during sign-in —
open the URL printed in the terminal in your Windows browser.

## Setup

Point accessboss at your accessboss server once:

```bash
accessboss setup https://<server>
```

This checks the URL against the server's public discovery endpoint and saves it to
`$XDG_CONFIG_HOME/accessboss/config.yaml` (default `~/.config/accessboss/config.yaml`). It
does not sign you in and needs no browser, so it can go in onboarding scripts; running
`accessboss` signs in when needed. That URL is the only local setting: sign-in
parameters, scopes and Boundary settings are fetched from the server on every run, so they
change without a new release. `ACCESSBOSS_SERVER=https://...` overrides the saved server,
e.g. to try a test deployment.

## Usage

```bash
accessboss          # request access
accessboss logout   # remove stored tokens
```

1. accessboss signs you in when it starts: it reuses a valid stored token, silently
   refreshes an expired one, and only opens the browser when neither works.
2. Pick a scope from the filterable list (type to filter, arrows to move, Enter to select).
3. Pick a duration (1 hour, 4 hours or 24 hours) and enter a reason.
4. accessboss sends the request and, if needed, waits until the grant is active.
5. For database scopes: sign in to Boundary and receive an ephemeral username and password.

When a newer release exists, the picker shows an update banner.

### Where tokens are stored

- The refresh token is kept in the OS credential store (macOS Keychain, or the Secret
  Service on Linux) under the service name `accessboss`.
- The short-lived access and ID tokens are kept in
  `$XDG_STATE_HOME/accessboss/tokens/<client_id>.json` (default `~/.local/state/...`,
  mode `0600`). Without a credential store (e.g. headless Linux), the refresh token is
  stored in that file too.

## Server API

All paths are relative to the server URL. Every request carries the client version in
`X-Accessboss-Version` and `User-Agent: accessboss/<version> (<os>/<arch>)`. The server can
answer any request with `426 Upgrade Required` and `{"message": "..."}` to make old clients
ask the user to upgrade. Authenticated endpoints take `Authorization: Bearer <access token>`;
`401` makes the client fetch a new token once and retry.

**`GET /access/discovery`** — no authentication. How to sign in:

```json
{
  "oidc": {
    "client_id": "00000000-0000-0000-0000-000000000000",
    "tenant_id": "00000000-0000-0000-0000-000000000000",
    "api_scope": "api://00000000-0000-0000-0000-000000000000/.default",
    "authority": "optional, defaults to https://login.microsoftonline.com/<tenant_id>"
  }
}
```

The client is a public OIDC client (authorization code + PKCE, no secret) registered for
`http://localhost` redirects on any port, and requests `openid profile email offline_access`
plus `api_scope`.

**`GET /access/config`** — authenticated. What the user can request:

```json
{
  "group_prefix": "AWS_SSO_",
  "support_hint": "ask in #access-help",
  "boundary": {
    "addr": "https://boundary.example.com",
    "auth_method_id": "amoidc_XXXXXXXXXX",
    "scope_id": "o_XXXXXXXXXX"
  },
  "scopes": {
    "s3": { "description": "Full access to S3" },
    "example_db_read_only": {
      "description": "Read-only access to the example database",
      "boundary": { "target_name": "example-db-read-only", "scope_id": "p_XXXXXXXXXX" }
    }
  }
}
```

`group_prefix` (default `AWS_SSO_`) and `support_hint` (appended to timeout errors) are
optional. A scope with a `boundary` block is a database scope; `boundary` is required when
any scope has one.

**`POST /access/response`** — authenticated. Requests access:

```json
{
  "scope": "s3",
  "duration": "1h",
  "reason": "investigating incident",
  "requester": "Jane Doe",
  "requesterEmail": "jane@example.com",
  "messageId": "N/A"
}
```

`duration` is one of `1h`, `4h`, `24h`. `200` means the user already has the access; `202`
(or `503`) means the grant was started and is provisioned asynchronously.

**`GET /access/status`** — authenticated. The caller's current groups:

```json
{ "user": "jane@example.com", "groups": ["AWS_SSO_s3"] }
```

After a `202` the client polls this every 5 seconds for up to 5 minutes until
`<group_prefix><scope>` appears.

**HashiCorp Boundary.** For database scopes accessboss runs the `boundary` CLI (install
with `brew install hashicorp/tap/boundary`): `boundary authenticate oidc`, then
`boundary targets list` until the target is visible (re-authenticating every 30 seconds for
up to 3 minutes while group changes propagate), then `boundary targets authorize-session`
to obtain brokered username/password credentials.

## Development

```bash
go build -o accessboss .
go vet ./...
go test ./...
go run . setup https://<server>   # local builds report version "dev"
```

## Releasing

1. Merge changes to `main`.
2. Tag and push:
   ```bash
   git tag v1.2.3
   git push origin v1.2.3
   ```
3. The [Release workflow](.github/workflows/release.yml) runs GoReleaser, which builds
   darwin/linux × amd64/arm64 archives, publishes a GitHub Release, and updates the formula
   in [kry-oss/homebrew-tap](https://github.com/kry-oss/homebrew-tap).

Tags follow [semver](https://semver.org/) with a `v` prefix. The workflow writes to the tap with a
short-lived token from the kry-oss tap GitHub App (installed only on `kry-oss/homebrew-tap`),
using the org variable `HOMEBREW_TAP_APP_ID` and org secret `HOMEBREW_TAP_APP_PRIVATE_KEY`.

## Security

See [SECURITY.md](SECURITY.md) for how to report vulnerabilities.

## License

[MIT](LICENSE)
