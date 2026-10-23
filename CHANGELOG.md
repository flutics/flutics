# Changelog

## Unreleased

- Canonical release pipeline: `scripts/release.sh` and `make release` (vet, test,
  aio build, container smoke test, optional `PUSH=1` for all image tags).
- Single-host guide: [`docs/hosting/single-host.md`](docs/hosting/single-host.md)
  (all-in-one Compose, bind-mounted `data/`, Watchtower, migration from
  `docker run`).

## 1.2.0

- Instance admins see when a newer release exists on the configured container image (registry tag check every six hours).
- Optional Watchtower sidecar: **Update now** runs `pg_dump`, triggers the HTTP API, and records an audit entry.
- Release images publish `X.Y.Z`, `X.Y`, `X`, and `latest` tags and bake `MEADOW_UPDATE_IMAGE` at build time; self-hosters can pin the major tag (for example `example/meadow:1`) for in-major updates.

## 1.1.1

Prior release.
