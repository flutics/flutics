# Operations

Hosting runbooks live in [hosting/operations.md](hosting/operations.md). For a
short hosted-instance checklist (version, audits, purge backlog, installs), see
[operations/hosted-check.md](operations/hosted-check.md). This page covers
platform behaviour operators tune in production.

## Audit log

Security-relevant actions are written asynchronously to `flutics.audit_events`
(batched inserts with synchronous fallback when the queue is full; events are
never dropped). Each row has actor kind (`user`, `external`, `anonymous`,
`service`, `mcp`, `hook`), client IP, user agent, action, target type/id, app slug,
`X-Request-Id` as `request_id`, outcome (`ok`, `denied`, `error`), optional HTTP
status, and a `details` JSON object (column names for mutations, never secret
values). Examples: sign-in success and failure, logout, permission denials,
token create/revoke, membership and role changes, app publish/delete, grants,
SCIM changes, settings updates, `allowlist.update` (before/after patterns), `upload.create` / `upload.delete`, per-tool
`mcp.tool` calls, `query.run`, `action.mutation` (table, row id, changed
column names only — never argument values), `app.hook_call` (signed inbound
`POST …/hooks/{id}`: app, action, outcome, HTTP status, body size, denial reason
— never signature, secret, body, or args), and `app.webhook_call` (sync
`call_webhook` and `after_commit` outbox delivery: method, target hostname,
outcome and HTTP status — never URL, path, or signing secrets).

Retention defaults come from the environment: `FLUTICS_AUDIT_RETENTION_DAYS`
(default **365** for audit). Instance admins override all three windows under
**Settings → Data retention** (`events_days`, `webhook_deliveries_days`,
`audit_days`, `email_days`; `0` keeps that category forever). The daily cluster **retention**
job batch-deletes `flutics.events`, `flutics.webhook_deliveries`, `flutics.email_outbox`,
legacy
`flutics.audit_log`, and `flutics.audit_events` older than the configured days
(sessions still expire on their own TTL).

Workspace admins (`workspaces:update`) use
`GET /api/v1/workspaces/{ws}/audit` and `GET …/audit/{id}` with filters
`event`, `actor`, `from`, `to`, `limit`, `cursor`. Instance admins also have
`GET /api/v1/admin/audit` (optional `workspace=` slug filter) and
`GET /api/v1/admin/audit/{id}`; `?format=csv` on the list endpoint streams CSV.
`GET …/audit/export?format=csv|jsonl` keeps workspace-scoped export (CSV is UTF-8 with BOM and neutralizes formula injection). The shell
**Audit** page links each row to `/w/{ws}/audit/{id}`; **Users** can filter by group when groups exist.

`POST /api/v1/workspaces/{ws}/export` (session, `workspaces:update` and `apps:read`) streams a zip with `manifest.json` and one CSV per manifest-declared table for each app in that workspace (`<app-slug>/<table>.csv`). Export uses the caller’s identity and RLS, caps total rows and uncompressed bytes, and is rate-limited; **Settings → Workspace → General** has **Export workspace data**.

## Query limits

Instance defaults: `FLUTICS_DEFAULT_QUERY_TIMEOUT` (10s), `FLUTICS_DEFAULT_MAX_ROWS`
(5000), `FLUTICS_MAX_RESULT_BYTES` (10 MiB). Workspaces may tighten caps in
`flutics.workspaces.query_limits` (`max_rows`, `max_bytes`, `timeout`). Manifest
`limits` are capped by the workspace and instance ceilings. Timeouts return HTTP
**408** (`query_timeout`); oversized results return **413** (`result_too_large`).

## Memory and load shedding

In a container with a memory cap, the server sets `GOMEMLIMIT` from the cap
unless you set it yourself. Near the cap, new requests get **503** `overloaded`
with `Retry-After`; see [load-test.md](operations/load-test.md) for the limits.

Each password hash or check needs 64 MiB, so only 2 to 4 run at once: one per
512 MiB of the cap, 4 without a cap. Others wait up to 10 seconds and then get
the same 503. Changing your own password does two (check the old one, hash the new
one), so it can take twice that. A proxy in front of the server should allow at
least 30 seconds.

## Rate limiting

Shared limits use Redis (`FLUTICS_REDIS_URL`) with GCRA when configured; otherwise
each instance uses an in-memory bucket. When Redis is unreachable, non-auth
endpoints fail open (logged); sign-in and SSO use the in-memory fallback (fail
closed to local limits). Redis calls give up after 200 ms, and `/readyz` stays
`200` but reports `ready (degraded: redis unavailable)`; alert on
`flutics_degraded`.

## Quotas

Platform defaults come from `FLUTICS_QUOTA_*` env vars. Overrides live in
`flutics.quotas` (scope `platform`, `workspace`, `app`, or `user`). Effective
limit is the most specific override, capped by its parent. Usage is tracked in
`flutics.usage_counters`. Admin API: `GET /api/v1/admin/usage`,
`GET|PUT /api/v1/admin/quotas`. Workspace admins manage limits on Settings →
Quotas (workspace, app, or user scope).

Enforcement: `storage_bytes` and `upload_count` on staged upload;
`rows_per_table` on `insert_data` and transaction `insert` mutations (cached
`count(*)`, 5m TTL); `apps_per_workspace` when publishing a new app;
`users_per_workspace` on `AddMember` (invite, SCIM, SSO); `mcp_calls_per_day`
before each MCP tool call. Hard limits return **403**; rate-style metrics return
**429**.

## Telemetry

Self-hosted servers send one anonymous usage report a day so we know which
versions and deployment shapes are in use. It is **on by default**, and the
startup log says so in one line.

**Turn it off** with any of:

| Where | Setting |
|---|---|
| Environment | `FLUTICS_TELEMETRY=off` (also `false`, `0`, `no`) or `DO_NOT_TRACK=1` |
| docker compose | `environment: { FLUTICS_TELEMETRY: "off" }` in `docker-compose.yml`, or `FLUTICS_TELEMETRY=off` in `.env` |
| ECS task definition | `{"name": "FLUTICS_TELEMETRY", "value": "off"}` in the container's `environment` |
| UI | Settings > Telemetry > "Send usage report" (instance admins; audited) |

The environment wins: when it turns telemetry off, the UI switch is disabled and
says why. `FLUTICS_TELEMETRY_URL` sets the collector endpoint (default
`https://telemetry.flutics.com/v1/ping`). Override it when you run your own collector.

**What is sent.** Settings > Telemetry > "View payload" shows the exact JSON
for the next report and the last one sent. Schema version 1, every field:

| Field | Example | Meaning |
|---|---|---|
| `schema` | `1` | payload version |
| `installation_id` | random UUID | generated in this installation's database; not derived from anything |
| `version` | `0.4.0` | Flutics release |
| `go_version`, `os`, `arch` | `go1.24.4`, `linux`, `amd64` | build platform |
| `deployment.container` | `ecs` | `none`, `docker`, `kubernetes` or `ecs` |
| `deployment.instances` | `3` | server instances with a heartbeat in the last 2 minutes |
| `deployment.storage` | `s3` | `local`, `s3` or `postgres` |
| `deployment.rate_limit` | `postgres` | `memory`, `postgres` or `redis` |
| `deployment.events` | `postgres-outbox` | `postgres-outbox` or `inprocess` |
| `deployment.postgres` | `17` | Postgres major version |
| `counts.workspaces`, `counts.users`, `counts.apps`, `counts.published_apps` | `10-99` | bucketed: `0`, `1-9`, `10-99`, `100-999`, `1000-9999`, `10000-99999`, `100000+` |
| `counts.queries_24h`, `counts.actions_24h` | `1000-9999` | bucketed runtime calls in the last 24 hours |
| `features.sso`, `features.scim`, `features.snowflake` | `true` | whether any workspace uses them |

Never sent: emails, names, hostnames, IP addresses (the collector does not store
the sender's IP either), workspace or app names, SQL, data, tokens or secrets.
The collector rejects payloads with unknown fields.

**When.** One report `FLUTICS_TELEMETRY_DELAY` (5 min) after startup, then every
`FLUTICS_TELEMETRY_INTERVAL` (24 h) with up to an hour of jitter. Only one
instance per cluster sends (a `flutics.jobs` claim). Requests time out after 10 s
and never block anything. After a failed attempt Flutics retries about once an
hour for the first three failures, then waits for the normal daily schedule until
a report succeeds. Instance admins see the last attempt, the next try and any
error in Settings > Telemetry; at most one warning per day is written to the log.

## Software updates (self-hosted)

Instance admins see **Settings > Telemetry > Software updates** when a newer
`X.Y.Z` release exists on the configured image within the running major
version. The server polls registry tags about every six hours (and once at
start-up), or admins can click **Check for updates** for an immediate lookup
(`POST /api/v1/admin/update/check`, throttled to once per 10 seconds). Manual
checks still work when automatic polling is disabled; with `DO_NOT_TRACK=1` only
the registry tag lookup runs (no Flutics telemetry). Published images set `FLUTICS_UPDATE_IMAGE` at build time
(`IMAGE=example/flutics ./scripts/build-aio.sh` or `make release` / the release
workflow’s `UPDATE_IMAGE` build arg). Source builds leave it unset and skip checks. Disable
with `FLUTICS_UPDATE_CHECK=off` or `DO_NOT_TRACK=1`.

Release images publish `X.Y.Z`, `X.Y`, `X`, and `latest`. Pin the **major** tag
(for example `example/flutics:1`) so in-major updates do not jump
to the next major line.

Optional **Update now** (`FLUTICS_UPDATER_URL`, `FLUTICS_UPDATER_TOKEN`) runs
`pg_dump` into `FLUTICS_DATA_DIR/backups/`, writes an audit entry, then calls
the Watchtower HTTP API in the background (the admin API returns `202` once the
backup finishes). The dump uses `FLUTICS_BACKUP_DATABASE_URL` when set,
otherwise `FLUTICS_ADMIN_DATABASE_URL`, otherwise `DATABASE_URL` — the role must
be able to read all rows (the runtime app role is restricted by row-level security). The all-in-one image sets `FLUTICS_BACKUP_DATABASE_URL` to a dedicated
`flutics_backup` role (password in `/data/postgres/.backup_pw`). See
[`docs/hosting/operations.md`](hosting/operations.md)
and [`docs/hosting/examples/docker-compose-watchtower.yml`](hosting/examples/docker-compose-watchtower.yml).

## Telemetry collector (flutics-cloud)

`cmd/flutics-cloud` receives reports and publishes the latest release. It is a
separate service with its own database (schema `cloud`, embedded migrations).

| Endpoint | |
|---|---|
| `POST /v1/ping` | validates the v1 payload strictly; rate-limited per installation (4/h) and per IP (60/h); returns 202 |
| `GET /v1/latest` | `{version, published_at, changelog_url, notes}` |
| `GET /v1/admin/stats` | `Authorization: Bearer $FLUTICS_CLOUD_ADMIN_TOKEN`: installs, active over 7 and 30 days, version distribution |
| `GET /healthz` | liveness |

Configuration: `FLUTICS_CLOUD_DATABASE_URL` (or `DATABASE_URL`),
`FLUTICS_CLOUD_ADDR` (`:8090`), `FLUTICS_CLOUD_ADMIN_TOKEN`,
`FLUTICS_TRUSTED_PROXIES`, and `FLUTICS_CLOUD_LATEST_VERSION`,
`FLUTICS_CLOUD_CHANGELOG_URL`, `FLUTICS_CLOUD_RELEASE_NOTES` to set the release at
startup. Build with `Dockerfile.cloud`; `docker compose --profile cloud up`
runs it on :8090.

## AWS target

```
Route 53 ─► CloudFront ─┬─► S3 (OAC)        shell SPA, toolchain, app bundles (immutable, versioned paths)
                        └─► ALB ─► ECS Fargate (flutics-server, N tasks, private subnets)
                                     ├─► RDS for PostgreSQL (Multi-AZ, TLS, IAM auth, encrypted)
                                     ├─► ElastiCache for Valkey/Redis (optional: rate limits, TLS)
                                     ├─► S3 (bundle storage: FLUTICS_STORAGE=s3 or Settings > Storage)
                                     └─► Secrets Manager (FLUTICS_SECRET, OIDC/Snowflake client secrets, webhook secrets)
```

- Two hostnames: `flutics.example.com` (shell + API) and a separate registrable
  domain for app content (e.g. `flutics-apps.example.net`), so the iframe is
  cross-site. CloudFront serves `/apps/*` and `/tc/*` from S3, with a response
  headers policy or a CloudFront Function setting the CSP.
- ECS tasks run `flutics-server -migrate` as a one-off task before rolling deploys
  (tasks also migrate on start, serialized by an advisory lock). A logical
  restore needs the app roles before `pg_restore` and `flutics-server -repair`
  after it (see [backup-restore.md](hosting/backup-restore.md)).
- ALB target group health check: `/readyz`; deregistration delay ≥
  `FLUTICS_DRAIN_DELAY`. Details in [Scaling out](architecture.md#scaling-out).
- WAF on CloudFront/ALB for coarse rate limiting at the edge. CloudWatch logs and
  metrics come from structured logs.

Step by step (ALB host rules, task definition, RDS roles, S3 policy, autoscaling):
[`docs/hosting/aws.md`](hosting/aws.md).

## Secret rotation

`FLUTICS_SECRET` signs short-lived app tokens, SSO state cookies, and seals
storage keys, IdP client secrets, and connection passwords in Postgres. Rotating
it without overlap breaks existing ciphertext until secrets are re-entered.

**Platform key (`FLUTICS_SECRET`):**

1. Generate a new secret (≥ 32 random characters).
2. Set `FLUTICS_PREVIOUS_SECRET` to the **current** value (deliberately not
   `FLUTICS_SECRET_PREVIOUS`, which would collide with `FLUTICS_SECRET_<NAME>`
   webhook env vars).
3. Deploy with the new `FLUTICS_SECRET`. App tokens, SSO, and sealed fields keep
   working (JWT `kid` header and optional previous key for legacy blobs).
4. Run `flutics-server -reseal` once (same database URL as the server) to
   re-encrypt every sealed column under the new key.
5. Remove `FLUTICS_PREVIOUS_SECRET` after reseal succeeds.

**Webhook HMAC:** overlap with `FLUTICS_WEBHOOK_SIGNING_SECRET_PREVIOUS` or
`FLUTICS_SECRET_<SIGN>_PREVIOUS`; receivers should accept any `v1=` in
`Flutics-Signature`.

**SCIM bearer tokens:** rotate by revoking old tokens in Settings → SSO & SCIM;
optional `expires_in_days` on create limits long-lived tokens.

Details: [`docs/hosting/operations.md`](hosting/operations.md#secret-rotation).

During overlap, new sealed values use a versioned blob prefix; `-reseal` writes
that format for all stored secrets. **Do not roll back** to Flutics ≤1.5.x after
`-reseal` unless you restore the old `FLUTICS_SECRET` and re-enter secrets in
Settings. Upgrade every instance before rotating.

## Configuration

| Variable | Default |
|---|---|
| `FLUTICS_ENV` | unset; `production` enables strict startup checks (HTTPS URLs on different registrable domains, TLS to Postgres unless `FLUTICS_DB_ALLOW_INSECURE`, no seed or debug flags, telemetry URL not the example default when telemetry is on) and HSTS (`includeSubDomains`) on both listeners |
| `FLUTICS_DATABASE_URL` or `DATABASE_URL` | `postgres://flutics:flutics@localhost:5432/flutics?sslmode=disable` |
| `FLUTICS_BACKUP_DATABASE_URL`, `FLUTICS_ADMIN_DATABASE_URL` | unset; `pg_dump` for **Update now** uses backup URL, then admin URL, then `DATABASE_URL` |
| `FLUTICS_DB_MAX_CONNS`, `FLUTICS_DB_MIN_CONNS` | `20`, `0` (per instance; `pool_max_conns` in the URL also works) |
| `FLUTICS_MAX_CONNS_PER_APP`, `FLUTICS_RESERVED_CONNS` | `0`, `0` (both off). `FLUTICS_MAX_CONNS_PER_APP` caps concurrent app runtime sessions per app; `FLUTICS_RESERVED_CONNS` holds that many pool connections back so platform requests are never starved by app traffic. Over the limit an app request returns **503** with `Retry-After` after waiting up to 2s (`pool_exhausted`) |
| `FLUTICS_DB_IAM_AUTH`, `FLUTICS_DB_REGION` | `false`; region defaults to `AWS_REGION` (RDS IAM tokens, TLS required) |
| `FLUTICS_DB_ALLOW_INSECURE` | `false`; with `FLUTICS_ENV=production`, allows `sslmode=disable` on a private network (logs a warning) |
| `FLUTICS_BOOTSTRAP_ADMIN_EMAIL`, `FLUTICS_BOOTSTRAP_ADMIN_PASSWORD` | unset; first start on an empty DB names the default org (`FLUTICS_BOOTSTRAP_ORG`) and creates the workspace and Owner (no demo data). Credentials are validated before any writes; bootstrap runs in one transaction and reuses an existing workspace slug left by a failed attempt. Optional `FLUTICS_BOOTSTRAP_ORG`, `FLUTICS_BOOTSTRAP_WORKSPACE`. Also `flutics-server -bootstrap-admin`. |
| `REDIS_URL` or `FLUTICS_REDIS_URL` | unset; `redis://` or `rediss://` (TLS) for shared rate limits, quota counters and the app cache. An invalid URL stops startup |
| `FLUTICS_RATE_LIMIT_BACKEND` | `auto` (Redis when `REDIS_URL` is set; Postgres when `FLUTICS_ENV=production`; else in-memory); `postgres`, `redis`, or `memory` |
| `FLUTICS_AUDIT_RETENTION_DAYS` | `365` (default audit window when no Settings → Data retention override) |
| `FLUTICS_QUOTA_STORAGE_BYTES`, `FLUTICS_QUOTA_UPLOAD_COUNT`, `FLUTICS_QUOTA_ROWS_PER_TABLE` | `0` = unlimited platform defaults; override per scope in `flutics.quotas` (platform scope: instance administrators only) |
| `FLUTICS_QUOTA_ACTIONS_PER_MINUTE`, `FLUTICS_QUOTA_DELIVERIES_PER_MINUTE`, `FLUTICS_QUOTA_QUERIES_PER_MINUTE`, `FLUTICS_QUOTA_MCP_CALLS_PER_DAY` | `0` = unlimited; action/query/MCP return **429** when exceeded; deliveries over `deliveries_per_minute` are deferred to the next minute |
| `FLUTICS_QUOTA_APPS_PER_WORKSPACE`, `FLUTICS_QUOTA_USERS_PER_WORKSPACE` | `0` = unlimited; hard limits return **403** `quota_exceeded` |
| `FLUTICS_EVENTS` | `outbox`; `inprocess` for the in-memory queue |
| `FLUTICS_TRUSTED_PROXIES` | unset; CIDRs or IPs of load balancers, or `private` |
| `FLUTICS_INSTANCE_ID` | random `i-…` per process |
| `FLUTICS_INSTANCE_ADMINS` | unset; comma-separated user emails granted `is_instance_admin` on every server start (in addition to explicit grants in the UI) |
| `FLUTICS_DRAIN_DELAY`, `FLUTICS_SHUTDOWN_TIMEOUT` | `0s`, `25s` |
| `FLUTICS_HTTP_READ_HEADER_TIMEOUT`, `FLUTICS_HTTP_READ_TIMEOUT`, `FLUTICS_HTTP_WRITE_TIMEOUT`, `FLUTICS_HTTP_IDLE_TIMEOUT` | `10s`, `60s`, `10m`, `120s` (both HTTP listeners). Publish uploads extend the request read deadline to `FLUTICS_HTTP_WRITE_TIMEOUT` for the multipart body. |
| `FLUTICS_HSTS_MAX_AGE` | `31536000` when `FLUTICS_ENV=production`; unset otherwise (`0` disables HSTS). Sends `Strict-Transport-Security: max-age=…; includeSubDomains` on both listeners. Invalid values fail startup in production. |
| `FLUTICS_LOG_LEVEL` | `info` (`debug`, `warn`, `error`; `debug` refused in production) |
| `FLUTICS_LOG_FORMAT` | `text` locally; published images set `json` |
| `FLUTICS_METRICS` | off; set `on` to expose `GET /metrics` on the shell listener |
| `FLUTICS_METRICS_TOKEN` | when metrics are on, optional bearer token for scrapes (required in production) |
| `FLUTICS_OTLP_ENDPOINT` | unset (tracing off); OTLP/HTTP collector URL, for example `http://otel-collector:4318`. When set, every request is a server span with child `db.query` spans, and access logs carry `trace_id` |
| `FLUTICS_DEFAULT_QUERY_TIMEOUT`, `FLUTICS_MAX_QUERY_TIMEOUT` | `10s`, `30s` (per-query `statement_timeout`; manifest `limits.timeout` cannot exceed the max; workspace `query_limits` JSON tightens further) |
| `FLUTICS_DEFAULT_MAX_ROWS`, `FLUTICS_MAX_ROWS` | `5000`, `10000` (manifest `limits.max_rows` is capped by the max; truncated results set `truncated: true` and `reason`: `rows` or `bytes`) |
| `FLUTICS_MAX_RESULT_BYTES` | `10485760` (10 MiB; manifest `limits.max_bytes` may be lower) |
| `FLUTICS_DEFAULT_ACTION_TIMEOUT`, `FLUTICS_DEFAULT_TRANSACTION_TIMEOUT`, `FLUTICS_MAX_ACTION_TIMEOUT` | `5s`, `15s`, `30s` (manifest action `limits.timeout` on data actions and `transaction`; capped by the max) |
| `FLUTICS_LOCK_TIMEOUT` | `2s` (`lock_timeout` on every app transaction; row-lock waits return **409** with a clear message; `idle_in_transaction_session_timeout` uses `FLUTICS_MAX_ACTION_TIMEOUT`) |
| `MCP_SERVER_ENABLED` | `true`: MCP over HTTP at `/mcp` |
| `FLUTICS_AGENT_RESULT_BYTES` | `262144` (256 KiB): byte cap for one agent tool result; truncation is explicit |
| `FLUTICS_AGENT_PAGE_ROWS` | `100`: default page size for agent queries (capped by the query's `limits.max_rows`) |
| `FLUTICS_TELEMETRY`, `DO_NOT_TRACK` | on; `FLUTICS_TELEMETRY=off` or `DO_NOT_TRACK=1` turns telemetry off |
| `FLUTICS_TELEMETRY_URL` | `https://telemetry.flutics.com/v1/ping` |
| `FLUTICS_RELEASE_URL` | `https://telemetry.flutics.com/v1/latest` |
| `FLUTICS_TELEMETRY_DELAY`, `FLUTICS_TELEMETRY_INTERVAL` | `5m`, `24h` |
| `FLUTICS_UPDATE_CHECK`, `DO_NOT_TRACK` | on; `FLUTICS_UPDATE_CHECK=off` or `DO_NOT_TRACK=1` turns registry update checks off |
| `FLUTICS_UPDATE_IMAGE` | unset (disables update checks); baked into release images at build time (`UPDATE_IMAGE` / `IMAGE=…`); override to point at another repository. Bare `user/repo` uses Docker Hub; `ghcr.io/…` uses GHCR |
| `FLUTICS_UPDATE_INTERVAL` | `6h` |
| `FLUTICS_UPDATER_URL`, `FLUTICS_UPDATER_TOKEN` | unset; when both are set, instance admins can run **Update now** (Watchtower HTTP API) |
| `FLUTICS_ADDR` / `FLUTICS_CONTENT_ADDR` | `:8080` / `:8081` |
| `FLUTICS_PUBLIC_URL` / `FLUTICS_CONTENT_URL` | `http://localhost:8080` / `http://127.0.0.1:8081` |
| `FLUTICS_SECRET` | dev value; required (≥32 chars) when the public URL is not localhost |
| `FLUTICS_PREVIOUS_SECRET` | unset; previous platform key during rotation (see [Secret rotation](#secret-rotation)) |
| `FLUTICS_PREVIOUS_SECRET_TTL` | `15m`; after each process start, JWT, SSO state, and signed file URLs accept the previous key only within this window (`0` disables previous-key verify; sealed blobs still decrypt with `FLUTICS_PREVIOUS_SECRET`) |
| `FLUTICS_STORAGE`, `FLUTICS_DATA_DIR`, `FLUTICS_STORAGE_PATH` | `postgres` (or `local`, `s3`), `./data`, `$FLUTICS_DATA_DIR/bundles` |
| `FLUTICS_S3_BUCKET`, `FLUTICS_S3_REGION`, `FLUTICS_S3_PREFIX` | –, `AWS_REGION` or `us-east-1`, – |
| `FLUTICS_S3_ENDPOINT`, `FLUTICS_S3_PATH_STYLE` | for R2/MinIO, e.g. `http://127.0.0.1:9000`, `true` |
| `FLUTICS_S3_ACCESS_KEY_ID`, `FLUTICS_S3_SECRET_ACCESS_KEY` | static keys; default AWS credential chain when unset |
| `FLUTICS_CORS_ORIGINS` | extra allowed origins (comma-separated) |
| `FLUTICS_OIDC_ISSUER`, `FLUTICS_OIDC_CLIENT_ID`, `FLUTICS_OIDC_CLIENT_SECRET` | bootstrap SSO provider when no instance provider is stored (instance and per-workspace SSO can also be configured in Settings or `platform.yaml`) |
| `FLUTICS_WEBHOOK_ALLOWLIST` | bootstrap hosts `call_webhook` may reach (unioned with Settings → Allowlists; read-only in the UI) |
| `FLUTICS_EGRESS_ALLOWLIST` | bootstrap outbound hosts; when the effective egress list is non-empty, `call_webhook` must match it too |
| `FLUTICS_CONFIG_ENV_ALLOWLIST` | comma-separated exact environment variable names that self-hosted config `apply` may read from the **server** environment when the CLI did not send a value (default none). `flutics apply` / `flutics infra` read `from_env` on the machine running the CLI and send values in the apply request. The server’s own credential variables (database URLs, `FLUTICS_SECRET`, S3 and AWS keys, bootstrap passwords, webhook signing secrets, and similar) and the CLI’s own `FLUTICS_TOKEN` are always refused in `from_env`; `FLUTICS_OIDC_CLIENT_SECRET` is not refused so instance exports can name it when allowlisted. |
| `FLUTICS_WEBHOOK_MAX_BODY_BYTES` | `5242880` (5 MiB; max 32 MiB) response body returned by `call_webhook` |
| `FLUTICS_SECRET_<NAME>` | signing key for `request.sign` in webhook actions when the app does not declare that secret; ignored on hosted cells |
| `FLUTICS_WEBHOOK_SIGNING_SECRET` | default HMAC secret for `call_webhook` requests |
| `FLUTICS_WEBHOOK_SIGNING_SECRET_PREVIOUS` | unset; second `v1=` signature during webhook secret rotation |
| `FLUTICS_GIT_WEBHOOK_SECRET` | enables `/hooks/git` |
| `FLUTICS_GRANTS_V2` | `off` (default); `dual-write` mirrors binding writes into `access_grants`; `read` resolves `rbac.Effective` from `access_grants` (enable after backfill) with a 60s `grants_epoch` LRU cache, folder-scoped grants via `EffectiveInFolder`, and per-connection `connection_grants` via `EffectiveForConnection`; `write` is read + dual-write. |
| `GOMEMLIMIT` | 75% of the container's memory cap when there is one; set it to override. See [load-test.md](operations/load-test.md#cpu--memory) |
| `FLUTICS_DISABLE_RATE_LIMIT` | turns off all rate limits (tests only) |
| `FLUTICS_SEED`, `FLUTICS_SEED_PASSWORD` | dev/demo seed into the default org (no-op when demo data or a legacy `acme` org already exists); off in production; skipped when `FLUTICS_CELL_MODE` is on |
| `FLUTICS_INSECURE_COOKIES` | drop the `Secure` cookie flag (plain-http hosts other than localhost) |
| `FLUTICS_CELL_MODE`, `FLUTICS_CELL_BASE_DOMAIN`, … | off; see [docs/cell-contract-v1.md](cell-contract-v1.md). When on, tenant UI/API/MCP requests resolve org from `Host: {slug}.{FLUTICS_CELL_BASE_DOMAIN}`; OAuth/MCP metadata uses that org origin (not `FLUTICS_PUBLIC_URL`). **Apps need `FLUTICS_CONTENT_BASE_DOMAIN`**: a bare domain on a different registrable domain; each org's apps load from `https://{slug}.{FLUTICS_CONTENT_BASE_DOMAIN}`, so point a wildcard DNS record and TLS certificate for it at the content listener (`FLUTICS_CONTENT_ADDR`, `:8081`), preserving `Host`. `FLUTICS_CP_ADMIN_ORIGIN` and `FLUTICS_CP_ADMIN_TOKEN` let the cell call `POST /admin/v1/orgs/{slug}/members` for Settings → Add user enrollment links. If enrollment fails after the user is added locally, `POST /api/v1/workspaces/{slug}/users` returns HTTP 207 with `added`, `steps`, and `warnings` (never a hard error when the member exists). `/healthz` and `/_cell/v1/*` (except handoff) bypass host lookup. |
| `FLUTICS_CELL_MASTER_KEY`, `FLUTICS_CELL_MASTER_KEY_PREVIOUS` | Cell mode only: 32-byte KEK (base64, hex, or raw) wrapping per-org DEKs. Required in production when `FLUTICS_CELL_MODE` is on. Optional previous key during KEK rotation; call `POST /_cell/v1/kek/rewrap` before dropping it. |
| `FLUTICS_CELL_DELETED_PURGE` | off; cell mode only. When `true`, the daily job hard-deletes archived app rows past the 30-day window for every active org. Self-hosted (non-cell) behavior is unchanged. Use `flutics-server -purge-count` while this is off to preview counts. |
| `FLUTICS_MANAGED_POLICY` | `self` (default); `operator` reserved for cloud-managed cells (locks instance settings UI in a later release). Default `self` preserves today’s behavior. |
| `FLUTICS_OPERATOR_LOG_STORE` | on when Postgres is available; set `off` to skip persisting operator logs. Captures `http.access` and ERROR logs via a slog tee (secrets redacted; no bodies). |
| `FLUTICS_OPERATOR_LOG_RETENTION_DAYS` | 7; trims operator log rows by age and caps at 50k rows. |
| `FLUTICS_MARKETPLACE_URL` | `https://login.flutics.com`; public catalog origin for Settings → Marketplace and `GET /marketplace/v1/*` (HTTPS only, except loopback for tests). Signing keys are fetched from `/marketplace/v1/keys`. |
| `FLUTICS_MARKETPLACE_AUTO_UPDATE_INTERVAL` | `1h`; Go duration between catalog polls for marketplace app updates (`0` disables). |
