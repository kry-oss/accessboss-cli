# Security Policy

## Reporting a vulnerability

Please do not open a public issue for security problems. Report them privately through
GitHub's [private vulnerability reporting](https://github.com/kry-oss/accessboss-cli/security/advisories/new)
for this repository. Include the affected version, steps to reproduce and the impact you
expect. We aim to acknowledge reports within five working days.

## Supported versions

Only the latest release receives fixes.

## Scope notes

accessboss is a client. The only secrets it stores are OIDC tokens: the refresh token in
the OS credential store (falling back to a `0600` file when none is available) and the
short-lived access and ID tokens in a `0600` file under `$XDG_STATE_HOME/accessboss/`. It
prints Boundary-brokered database credentials to the terminal. The security of the
accessboss server, the OIDC application and Boundary is the responsibility of whoever
operates them.
