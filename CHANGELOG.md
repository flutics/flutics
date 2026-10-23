# Changelog

## 1.2.0

- Instance admins see when a newer release exists on the configured container image (registry tag check every six hours).
- Optional Watchtower sidecar: **Update now** runs `pg_dump`, triggers the HTTP API, and records an audit entry.
- Release images publish `X.Y.Z`, `X.Y`, `X`, and `latest` tags; self-hosters can pin the major tag (for example `ghcr.io/meadow-platform/meadow:1`) for in-major updates.

## 1.1.1

Prior release.
