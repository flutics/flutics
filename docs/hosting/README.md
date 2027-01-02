# Self-hosting Flutics

Flutics is one Go binary (`flutics-server`, built by the repository `Dockerfile`)
plus Postgres. This guide covers what every deployment needs, then one page per
target:

| Page | Target |
|---|---|
| [all-in-one.md](all-in-one.md) | Single Docker image (Postgres + Flutics) for CyberPanel Docker Manager and similar UIs |
| [single-host.md](single-host.md) | Same image on one VPS with Compose, bind-mounted data, and optional Watchtower |
| [vps.md](vps.md) | One Linux VPS with Docker Compose: Caddy, nginx, or CyberPanel / OpenLiteSpeed in front |
| [aws.md](aws.md) | ECS Fargate behind an ALB, RDS, optional ElastiCache, S3, Secrets Manager |
| [render.md](render.md) | Render, based on the committed [`render.yaml`](../../render.yaml) (free tier) |
| [other-platforms.md](other-platforms.md) | Fly.io, Railway, Kubernetes |
| [operations.md](operations.md) | Upgrades, scaling out, zero-downtime deploys |
| [backup-restore.md](backup-restore.md) | Backups, restore, DR drills, `flutics-server -repair` (single-host / Compose) |
| [examples/docker-compose-watchtower.yml](examples/docker-compose-watchtower.yml) | Optional Watchtower sidecar for admin-triggered in-place updates |

Copy-paste files are in [`files/`](files/): `compose.yml`, `compose.image.yml` (GHCR),
`Caddyfile`,
`env.example`, `nginx-flutics.conf`, `openlitespeed-*.vhost.conf`,
`openlitespeed.htaccess`, `ecs-task-definition.json`, `Dockerfile.rds`,
`kubernetes.yaml`, `fly.app.toml`, `fly.content.toml`.

Each page marks what was **verified** (run locally on 2026-10-08) and what is
**untested** (written from the code and the vendor's docs).

## Architecture: two origins

The server always opens two HTTP listeners. Both need their own public hostname
and TLS certificate, and the browser must reach both.

| Listener | Variable (default) | Public URL variable | Serves |
|---|---|---|---|
| App origin | `FLUTICS_ADDR` (`:8080`) | `FLUTICS_PUBLIC_URL` | shell SPA, `/api/v1`, `/mcp`, `/sso`, `/scim/v2`, `/hooks/git`, `/healthz`, `/readyz` |
| Content origin | `FLUTICS_CONTENT_ADDR` (`:8081`) | `FLUTICS_CONTENT_URL` | app iframes `/w/{workspace}/apps/{slug}/`, bundles, toolchain `/tc/…`, `/healthz`, `/readyz` |

```mermaid
flowchart LR
  B[Browser] -->|https://flutics.example.com| P[Reverse proxy / load balancer<br/>TLS for both hostnames]
  B -->|"https://apps.flutics-content.example.net<br/>(iframe)"| P
  A[Agents / CLI<br/>PAT] -->|/mcp, /api/v1| P
  P -->|:8080| S[flutics-server]
  P -->|:8081| S
  S --> PG[(Postgres 15+)]
  S -.->|optional| R[(Redis / Valkey<br/>rate limits)]
  S -.->|FLUTICS_STORAGE=s3| O[(S3 / R2 / MinIO<br/>bundles)]
```

- The iframe page on the content origin calls the API on the app origin with a
  short-lived app token. CORS, CSP `connect-src` and `frame-ancestors` are built
  from the two URLs, so they must be exactly what the browser sees: scheme, host
  and port, no trailing path.
- **Put the content origin on a different registrable domain** (for example
  `flutics.example.com` and `apps.flutics-content.example.net`), as the README's
  AWS target recommends and the planned production checks in
  `plans/production-readiness.html` (PR-03) require. Two subdomains of one
  domain work, but are same-site: app code could then set cookies for the
  parent domain. Platform hostnames on the Public Suffix List
  (`*.onrender.com`, `*.fly.dev`, `*.up.railway.app`) are already separate sites.
- Realtime uses server-sent events on
  `POST /api/v1/w/{ws}/apps/{slug}/realtime`; disable proxy buffering for that
  route (the supplied nginx config sets `proxy_buffering off`). MCP over HTTP
  answers with plain JSON (`GET /mcp` returns 405).
- The server reads only `X-Forwarded-For` (for the client IP) from the proxy.
  It does not use `Host` or `X-Forwarded-Proto`; the public URLs come from the
  environment.

## Requirements and sizing

| | Minimum | Notes |
|---|---|---|
| Postgres | 15+ (Compose uses 17) | The database user must own the database (or have `CREATE` on it) and have `CREATEROLE`: Flutics creates a schema and a `nologin` role per app. A superuser is not required; managed Postgres (RDS, Render) works. |
| flutics-server | 0.25 vCPU, 512 MB | About 140 MB resident at idle; the Render free tier (0.1 CPU, 512 MB) runs it slowly. Plan 0.5–1 vCPU and 1 GB per instance for real use. |
| Database size | 1 GB+ | Platform tables, one schema per app, and bundles too with `FLUTICS_STORAGE=postgres`. |
| Connections | `instances × FLUTICS_DB_MAX_CONNS + instances` | Pool default 20 per instance, plus one `LISTEN` connection each. |
| Redis / Valkey | optional | Only for shared rate limits across many instances; Postgres is the default store. |
| Disk | optional | Only for `FLUTICS_STORAGE=local` (single instance). |

## Configuration

Full list: README, [Configuration](../operations.md#configuration). For a
deployment:

**Required**

| Variable | Value |
|---|---|
| `DATABASE_URL` (or `FLUTICS_DATABASE_URL`) | `postgres://user:pass@host:5432/flutics?sslmode=require` |
| `FLUTICS_PUBLIC_URL` | `https://flutics.example.com` |
| `FLUTICS_CONTENT_URL` | `https://apps.flutics-content.example.net` |
| `FLUTICS_SECRET` | ≥ 32 random characters (`openssl rand -hex 32`). The server refuses to start without it unless the public URL is `http://localhost…` or `http://127.0.0.1…`. It signs app tokens and SSO state and seals stored secrets (storage keys, IdP and connection secrets): keep it stable and backed up. |

**Usually set**

| Variable | Default | When |
|---|---|---|
| `FLUTICS_TRUSTED_PROXIES` | unset | Always behind a proxy: CIDRs or IPs of the proxy/LB, or `private` (RFC 1918, loopback, ULA). Without it every request appears to come from the proxy and all users share one sign-in rate limit (10/min). |
| `FLUTICS_STORAGE` | `postgres` | `local` for single-node dev with disk; `s3` for object storage at scale. |
| `FLUTICS_S3_BUCKET`, `FLUTICS_S3_REGION`, `FLUTICS_S3_PREFIX`, `FLUTICS_S3_ENDPOINT`, `FLUTICS_S3_PATH_STYLE`, `FLUTICS_S3_ACCESS_KEY_ID`, `FLUTICS_S3_SECRET_ACCESS_KEY` | – | With `FLUTICS_STORAGE=s3`. Without keys the AWS default credential chain applies (task role). Can also be set in Settings > Storage. |
| `FLUTICS_TELEMETRY` / `DO_NOT_TRACK` | on | `FLUTICS_TELEMETRY=off` or `DO_NOT_TRACK=1` turns the daily anonymous report off ([what is sent](../operations.md#telemetry)). The report goes to the public collector (`https://telemetry.flutics.com/v1/ping`); set `FLUTICS_TELEMETRY_URL` only for your own collector, never to an internal compose host. |
| `MCP_SERVER_ENABLED` | `true` | `false` removes `/mcp` (404). |
| `FLUTICS_DB_MAX_CONNS` | `20` | Lower it on small databases. |
| `FLUTICS_DRAIN_DELAY` / `FLUTICS_SHUTDOWN_TIMEOUT` | `0s` / `25s` | Behind a load balancer: drain delay ≥ the LB's deregistration time. |
| `FLUTICS_OIDC_ISSUER`, `FLUTICS_OIDC_CLIENT_ID`, `FLUTICS_OIDC_CLIENT_SECRET` | – | Global SSO; redirect URI `https://flutics.example.com/sso/callback`. Per-workspace SSO is set in Settings. |
| `FLUTICS_WEBHOOK_ALLOWLIST`, `FLUTICS_EGRESS_ALLOWLIST`, `FLUTICS_CONFIG_ENV_ALLOWLIST`, `FLUTICS_WEBHOOK_MAX_BODY_BYTES`, `FLUTICS_WEBHOOK_SIGNING_SECRET`, `FLUTICS_SECRET_<NAME>` | – | Apps with `call_webhook` actions. Webhook allowlists are also editable in Settings; egress is instance-scoped plus this env list. `FLUTICS_CONFIG_ENV_ALLOWLIST` lists exact variable names config `from_env` may read from the **server** when the CLI did not send a value (default none); listed names must also be passed into the container. Env entries are the read-only bootstrap. Private addresses resolve only when the IP is listed in the env or instance list. |
| `FLUTICS_GIT_WEBHOOK_SECRET` | – | Enables `/hooks/git`. |

**Optional**: `REDIS_URL` (`redis://` or `rediss://` for TLS), `FLUTICS_DB_IAM_AUTH`
(RDS IAM tokens), `FLUTICS_LOG_LEVEL`, `FLUTICS_LOG_FORMAT`, `FLUTICS_METRICS`,
`FLUTICS_METRICS_TOKEN`, `FLUTICS_CORS_ORIGINS`, `FLUTICS_TELEMETRY_URL`. See
[observability](observability/README.md) for logs, Prometheus, Grafana, and alerts.

**Production**: set `FLUTICS_ENV=production` so the server refuses to start with
weak configuration (aggregated error listing every problem). **Do not set**:
`FLUTICS_INSECURE_COOKIES`, `FLUTICS_DISABLE_RATE_LIMIT`,
`FLUTICS_RATE_LIMIT_BACKEND=memory`, `FLUTICS_EVENTS=inprocess`,
`FLUTICS_LOG_LEVEL=debug`, or `FLUTICS_SEED` except once for the bootstrap below.

## Health checks and migrations

- `GET /healthz` (both listeners): liveness, no dependencies. Use it for
  container health checks.
- `GET /readyz` (both listeners): `503` while draining, while Postgres is
  unreachable or while migrations are pending. A Redis outage keeps it at `200`
  and the body says degraded. Use it for load balancer health checks on each
  origin.
- Every instance applies migrations at start under a Postgres advisory lock
  (727001), then built-in roles and seed data under 727002. Instances starting
  together wait for each other, so concurrent starts are safe.
  `flutics-server -migrate` runs them once and exits (for a deploy step).

## First admin (bootstrap)

**Production VPS / GHCR:** set `FLUTICS_BOOTSTRAP_ADMIN_EMAIL` and
`FLUTICS_BOOTSTRAP_ADMIN_PASSWORD` (optional `FLUTICS_BOOTSTRAP_ORG`,
`FLUTICS_BOOTSTRAP_WORKSPACE`). On first start, when the database has no users,
Flutics creates one org, one workspace and an Owner user with no demo apps. The
step is idempotent. Unset the bootstrap password after sign-in.

**Demo / Render:** start once with `FLUTICS_SEED=true` and `FLUTICS_SEED_PASSWORD`
(creates the Acme org, workspaces, users and groups plus `admin@acme.test`). Not allowed when
`FLUTICS_ENV=production`.

## Production checklist

- [ ] HTTPS on both hostnames; content origin on a separate registrable domain.
- [ ] `FLUTICS_PUBLIC_URL` / `FLUTICS_CONTENT_URL` match the public URLs exactly.
- [ ] `FLUTICS_SECRET` random, ≥ 32 characters, stored in a secret manager and
      backed up separately from the database.
- [ ] `DATABASE_URL` uses TLS (`sslmode=require`, or `verify-full` with the
      provider's CA), or `FLUTICS_DB_ALLOW_INSECURE=true` with `sslmode=disable`
      only on a private Docker/LAN network.
- [ ] `FLUTICS_TRUSTED_PROXIES` lists the proxy or load balancer addresses.
- [ ] Bundle storage is shared (`postgres` or `s3`) when running more than one
      instance; `local` only with one instance and a persistent volume.
- [ ] Backups: Postgres (including roles), bundle storage, `FLUTICS_SECRET`
      ([backup-restore.md](backup-restore.md)); a restore drill has been tried.
- [ ] `FLUTICS_SEED` off after the bootstrap; demo users suspended.
- [ ] Telemetry choice made (`FLUTICS_TELEMETRY=off` or leave on).
- [ ] SSO: global (`FLUTICS_OIDC_*`) or per workspace in Settings, redirect URI
      `https://<app host>/sso/callback`; SCIM base URL `https://<app host>/scim/v2`.
- [ ] HSTS: with `FLUTICS_ENV=production`, Flutics sends
      `Strict-Transport-Security: max-age=…; includeSubDomains` on both listeners
      (override with `FLUTICS_HSTS_MAX_AGE`; `0` disables). You can still add it
      at the proxy.
- [ ] Load balancer health check on `/readyz`; container health check on `/healthz`.
- [ ] `MCP_SERVER_ENABLED` decided; agents use workspace-bound PATs with minimal scopes.
