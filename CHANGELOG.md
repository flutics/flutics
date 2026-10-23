# Changelog

## Unreleased

- Release scripts: `build-aio.sh` honours `DOCKER` (same as `release.sh`); smoke-test temp data dir is world-executable so container Postgres can use `/data`, with root-owned cleanup via `alpine` when needed.

## 1.3.0

- Structured JSON or text logs (`MEADOW_LOG_FORMAT`) with per-request `request_id` (`X-Request-Id`), access lines (method, path, route template, status, duration, user and app when known), and redaction of secrets in log helpers.
- Prometheus metrics at `GET /metrics` when `MEADOW_METRICS=on`, optionally protected with `MEADOW_METRICS_TOKEN`; HTTP, app query/action, DB pool, job, readiness, and build-info series.
- Grafana dashboard and Prometheus alert rules under `docs/hosting/observability/`.
- Canonical release pipeline: `scripts/release.sh` and `make release` (vet, test, aio build, container smoke test, optional `PUSH=1` for all image tags).
- Single-host guide: [`docs/hosting/single-host.md`](docs/hosting/single-host.md) (all-in-one Compose, bind-mounted `data/`, Watchtower, migration from `docker run`).

## 1.2.0

- Instance admins see when a newer release exists on the configured container image (registry tag check every six hours).
- Optional Watchtower sidecar: **Update now** runs `pg_dump`, triggers the HTTP API, and records an audit entry.
- Release images publish `X.Y.Z`, `X.Y`, `X`, and `latest` tags and bake `MEADOW_UPDATE_IMAGE` at build time; self-hosters can pin the major tag (for example `example/meadow:1`) for in-major updates.

## 1.1.1

Prior release.
