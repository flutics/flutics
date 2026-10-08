# Meadow

Internal apps with a declarative backend. An app is a `meadow.yaml` manifest
(tables with row-level security, typed parameterized queries, actions, data
sharing contracts) plus a small React + antd bundle. Meadow migrates the schema,
runs every query as the signed-in user, and serves the app in a sandboxed iframe
inside one shell with a catalog, tabs, a command palette and admin pages.

Roadmap, decision log and plans: [`plans/index.html`](plans/index.html)
(production readiness, agent access, Dolibarr).

```
examples/        Sales CRM, Ops Tickets, Revenue Report, FX Rates (dataset)
cmd/meadow-server  API + shell origin (:8080) + app content origin (:8081)
cmd/meadow       CLI and MCP server
internal/        manifest, core (publish, runtime, sharing), server (HTTP, SCIM, SSO), rbac, auth, …
web/             shell SPA (React, antd, Vite) and the app toolchain (import map + SDK)
skills/meadow-apps/SKILL.md   guide for coding agents
AGENTS.md        rules for agents working on this repo (keep README.md and plans/ current)
plans/           roadmap, decision log and design plans (HTML; open plans/index.html)
```

## Run it

### Docker

```bash
docker compose up --build
# open http://localhost:8080
```

Compose starts Postgres 17 and the Meadow image (Go server + built shell +
toolchain). Seed data is loaded on first start (`MEADOW_SEED=true`).

### Native

Requirements: Go 1.24, Node 20, Postgres 15+ (a superuser role for the server,
because each app gets its own schema and database role).

```bash
createuser -s meadow; psql -c "alter role meadow password 'meadow'"; createdb -O meadow meadow
(cd web && npm ci && npm run build)          # shell → web/dist, toolchain → web/dist-toolchain
go build -o bin/meadow-server ./cmd/meadow-server
go build -o bin/meadow ./cmd/meadow
MEADOW_SEED=true ./bin/meadow-server         # http://localhost:8080
```

`scripts/dev-reset.sh` drops and re-seeds the local database and restarts the
server in the background. For shell development, `cd web && npm run dev` serves
the SPA on :5173 with the API proxied to :8080.

### Local dev sign-in

The seed creates the workspace **Acme Sales** (plus Acme Finance and Acme Ops)
with demo users, groups and the example apps. For local development only:

| | |
|---|---|
| Email | `admin@acme.test` |
| Password | `meadow-dev` (override with `MEADOW_SEED_PASSWORD`) |

Other seeded users share the same password. Never enable `MEADOW_SEED` outside a
local machine.

### Tests

```bash
go test ./...        # needs Postgres; uses MEADOW_TEST_DATABASE_URL or postgres://meadow:meadow@localhost:5432/postgres
```

S3 tests also run against a real S3-compatible endpoint when one is reachable
(`MEADOW_TEST_S3_ENDPOINT`, default `http://127.0.0.1:9000` with MinIO's
`minioadmin`/`minioadmin`; override with `MEADOW_TEST_S3_ACCESS_KEY_ID` /
`MEADOW_TEST_S3_SECRET_ACCESS_KEY`). Without one they skip; a fake S3 server
test always runs.

Each package creates its own `meadow_test_*` database. Tests skip (not fail) if
Postgres is unreachable, so check the output says `ok`, not `skipped`.

## Build an app

```bash
meadow login --url http://localhost:8080
meadow init vendor-reviews && cd vendor-reviews
meadow dev                    # publish, then republish on every save
meadow publish --dry-run      # show the migration plan
meadow publish                # records git sha, branch and origin when run in a repo
meadow publish --git https://github.com/acme/vendor-reviews --ref main --path .
meadow apps list
meadow query vendor-reviews list_items --args '{"limit": 5}'
```

The manifest format, SDK and sharing rules are in
[`skills/meadow-apps/SKILL.md`](skills/meadow-apps/SKILL.md); the JSON Schema is
served at `GET /api/v1/manifest/schema`.

### MCP

`meadow mcp` is an MCP server on stdio (official Go SDK) using the CLI's login.
Tools: `get_manifest_schema`, `scaffold_app`, `validate_manifest`,
`publish_app`, `list_workspaces`, `list_apps`, `get_app`, `run_query`,
`run_action`.

```json
{ "mcpServers": { "meadow": { "command": "meadow", "args": ["mcp"] } } }
```

### Push to deploy (stub)

`POST /hooks/git` accepts GitHub-style push webhooks signed with
`X-Hub-Signature-256` (HMAC-SHA256 of the body with `MEADOW_GIT_WEBHOOK_SECRET`;
the endpoint answers 503 while the secret is unset). It matches the pushed
repository against the `repo_url` recorded by earlier `meadow publish` runs and
inserts a `queued` row into `meadow.deploys` per matching app (or one
`unmatched` row), then returns `202 {"queued": [...], "sha": "..."}`.
A build worker is not part of the MVP; it would check out `sha` and run
`meadow publish --git <repo> --ref <sha>` with a workspace-bound token.

```bash
body='{"ref":"refs/heads/main","after":"<sha>","repository":{"full_name":"acme/vendor-reviews","clone_url":"https://github.com/acme/vendor-reviews.git"}}'
sig=$(printf '%s' "$body" | openssl dgst -sha256 -hmac "$MEADOW_GIT_WEBHOOK_SECRET" | sed 's/^.* //')
curl -X POST localhost:8080/hooks/git -H "X-Hub-Signature-256: sha256=$sig" -H 'X-GitHub-Event: push' -d "$body"
```

## Architecture

```
 browser ──► :8080 shell origin ─ React/antd SPA, /api/v1, /scim/v2, /sso, /hooks/git
    │                 │
    │ iframe          └── Go server ── pgx ──► Postgres
    ▼                                          ├─ meadow.*            platform tables
 :8081 content origin ─ /apps/{slug}/           ├─ app_{id}           one schema per app
   strict CSP, import map, /tc/{toolchain}/    ├─ exports_app_{id}   versioned export views
   app.js bundles                               └─ role app_{id}_rt   per-app runtime role
```

**Publishing.** `POST /api/v1/workspaces/{ws}/apps/publish` (multipart:
manifest, bundle) validates the manifest (YAML → typed model; SQL parsed with
the Postgres parser; one SELECT per query, no DDL, no schema-qualified names, no
unsafe functions), diffs it against the live version, and applies the plan in
one transaction: schema `app_{id}`, tables, RLS policies, export views and
grants. Destructive steps (drop/retype column, drop table) are refused with 409
unless `force` is set. Every query is then prepared against the migrated schema
so type errors fail the publish. The bundle goes to storage (see
[Storage](#storage)) and the version is registered.

**Runtime.** Queries and actions run in a transaction that sets
`meadow.user_id`, `meadow.user_email` and `meadow.groups` with `set_config`,
then `SET LOCAL ROLE app_{id}_rt`. That role owns nothing, can only reach its own
schema plus granted export views, and RLS policies call
`current_user_id()` / `has_group()`. Arguments are typed, bound as parameters,
and limited (rows, statement timeout, per-user rate limits).

**Apps in the browser.** The shell embeds each app in an iframe on a separate
origin (`MEADOW_CONTENT_URL`, `127.0.0.1:8081` locally) with
`sandbox="allow-scripts allow-same-origin allow-forms …"`; because it is a
different site, `allow-same-origin` gives the app no access to the shell's
cookies or DOM. The host page sets a nonce CSP (`connect-src` = API only,
`frame-ancestors` = shell only) and an import map that points React, antd,
icons, dayjs and `@meadow/sdk` at one shared toolchain build. The shell hands
the app a 5-minute HS256 app token over `postMessage` (`aud=app:{id}`), the SDK
refreshes it before expiry, and the runtime API accepts it only for that app's
queries and actions (CORS: content origin only, no credentials).

**Identity and access.**
- Local accounts: argon2id; sessions in an httpOnly, Secure, SameSite=Lax cookie,
  plus a CSRF token header and an Origin check on unsafe methods.
- OIDC SSO per workspace or global (PKCE, state, nonce); JIT provisioning;
  optional "require SSO".
- SCIM 2.0 `/scim/v2/Users` and `/Groups` with a per-workspace bearer token
  (Entra/Okta-style PATCH).
- Personal access tokens: hashed, scoped, optionally bound to a workspace,
  revocable.
- RBAC is workspace-scoped: permissions `apps|workspaces|groups|users × create/read/update/delete`
  plus `apps:execute`. Built-in roles are Owner, Admin, Builder (can delete only
  its own apps), Member and Viewer; custom roles are edited in the permissions
  matrix. Roles bind to users or groups.
- Every route declares its permission in one table (`internal/server/routes.go`),
  enforced by middleware. A test fails if a workspace route has none.
  Admins cannot grant permissions they do not hold.
- Rate limits (token buckets, burst = the limit, in memory per server
  process): 10/min per client IP on `POST /api/v1/auth/*`, 1200/min per user on
  the authenticated API, 600/min per user and app on the iframe runtime, and the
  manifest's `rate_limit` per query or action, user and app (defaults 120/min and
  60/min). Exceeding one returns 429. With several server tasks the effective
  limit multiplies; use WAF limits at the edge until a shared store exists. CORS
  is strict: same-origin plus explicit `MEADOW_CORS_ORIGINS`.

**Data sharing.** Tables are private by default. A table or a versioned
export (`deals_v1`, a view in `exports_app_{id}`) declares a visibility level:

| | who can import | approval |
|---|---|---|
| `private` | only the owning app | – |
| `protected` | apps or workspaces in `share_with`, or with an approved grant | the exporter's owner or a workspace admin |
| `public` | any app in the same workspace | none (other workspaces need a grant) |

Importers get `SELECT` on the export views only, with end-user RLS still on.
Writes across apps go through exported actions, which run under the exporter's
role and RLS. Grants are stored in `meadow.data_grants`; requests, approvals
and revocations are shown in the catalog, on the app detail page and on the
admin Data page. Workspace **datasets** (`kind: dataset`, admin-owned shared
tables such as FX Rates) are managed on the Data page or with
`POST /api/v1/workspaces/{ws}/datasets` and imported the same way.

## Storage

App bundles are stored under `<app id>/<version>/app.js`, either on the local
filesystem or in any S3-compatible bucket (Amazon S3, Cloudflare R2, MinIO, …;
`internal/storage`, aws-sdk-go-v2).

- **Environment**: `MEADOW_STORAGE=local|s3` plus the `MEADOW_STORAGE_PATH` /
  `MEADOW_S3_*` variables below. Without static keys the default AWS
  credential chain applies (task role, instance profile, `AWS_*`).
- **Settings > Storage** (instance admins, i.e. users who hold the Owner role
  in a workspace): a saved setting overrides the environment until you choose
  *Use server configuration*. *Test connection* checks the bucket
  (`HeadBucket`, then a write/read/delete probe under `.meadow-probe/`) without
  saving; *Save* runs the same check and refuses a backend that fails it.
- Access key ID and secret access key are write-only. They are stored in
  `meadow.instance_settings.secrets_enc`, sealed with AES-256-GCM under a key
  derived from `MEADOW_SECRET`, and the API returns only whether they are set
  (plus the last four characters of the key ID). A blank field on save keeps
  the stored value. Rotating `MEADOW_SECRET` makes stored secrets unreadable:
  save them again.
- Switching backends does not copy data. Bundles published earlier stay
  readable: the previous backend is kept as a read fallback while the process
  runs, and at startup the server always falls back to the local
  `$MEADOW_DATA_DIR/bundles` directory. Bundles left in a different bucket
  after a move need a republish (or a copy under the new prefix).

API: `GET|PUT|DELETE /api/v1/admin/settings/storage`,
`POST /api/v1/admin/settings/storage/test` with
`{"config": {"kind": "s3", "s3": {"bucket", "region", "endpoint", "path_style", "prefix", "access_key_id", "secret_access_key"}}}`.

## Events

The platform writes an event log: `app.published`, `app.deleted` and
`action.executed` (action id, kind, affected rows, HTTP status for webhooks,
and `via` for imported actions). Workspace admins (`workspaces:update`) browse it on
the admin **Events** page (filter by type, app or text; click a row for the
JSON payload) or with `GET /api/v1/workspaces/{ws}/events?type=&app=&q=&before=`.

Events go through a small queue interface (`internal/events`: `Publish`,
`Consume`, `Close`) to a persister that writes `meadow.events`. The only queue
shipped is in-process: events are published after the action commits, the
persister retries a failed write with backoff, and events still buffered when
the process exits are lost. A durable transport (Redis Streams, SQS) fits behind
the same interface.

## Outbound webhooks

`call_webhook` actions send an HTTP request to an allowlisted host
(`MEADOW_WEBHOOK_ALLOWLIST`). No redirects are followed and the timeout is 10s.
Each request carries:

| Header | |
|---|---|
| `Meadow-Delivery` | unique id per request (use it to deduplicate) |
| `Meadow-App`, `Meadow-Action` | the app slug and action id |
| `Meadow-Signature` | `t=<unix seconds>,v1=<hex HMAC-SHA256(secret, "<t>.<raw body>")>` |

The signing secret is the server secret named by the action's `request.sign`
(`sign: crm_hook` reads `MEADOW_SECRET_CRM_HOOK`), or else
`MEADOW_WEBHOOK_SIGNING_SECRET`. If `sign` names a secret that is not set, the
action fails instead of sending an unsigned request. Manifest `headers` cannot
override the signature.

To verify, recompute the HMAC over the timestamp, a dot and the raw request
body, compare it in constant time, and reject timestamps older than a few
minutes:

```python
import hashlib, hmac, time

def verify(secret: str, header: str, body: bytes, tolerance: int = 300) -> bool:
    parts = dict(p.split("=", 1) for p in header.split(","))
    ts = int(parts["t"])
    want = hmac.new(secret.encode(), f"{ts}.".encode() + body, hashlib.sha256).hexdigest()
    return abs(time.time() - ts) <= tolerance and hmac.compare_digest(want, parts["v1"])
```

```bash
# test vector: secret "secret", t=1700000000, body {}
printf '1700000000.{}' | openssl dgst -sha256 -hmac secret
# → b8569b78799ff9e3cbff0fc2d63a33a2b57f3282abd07c37ae5e8e7d79a5f163
```

Go code can use `auth.VerifyWebhook(secret, header, body, 0)` from
`internal/auth`.

## Connections

Queries run on **Meadow Postgres** (the platform database, one schema per app)
unless they name a connection. **Snowflake** connections are registered per
workspace and referenced by name from `meadow.yaml`; the manifest format,
validation and registry are in place, **execution is not**: running a Snowflake
query returns `501 Snowflake execution not available yet` until the driver and
OAuth sign-in exist.

**Registry.** Workspace admins (`workspaces:update`) manage connections under
**Settings > Connections**: name (fixed once created), account identifier
(`myorg-myaccount`), OAuth client ID and secret of the Snowflake security
integration, optional default role and default warehouse, and an optional
warehouse allowlist (empty = any). The client secret is write-only: sealed with
AES-256-GCM under `MEADOW_SECRET` in `meadow.connections`, never returned (the API
reports `has_secret`); a blank secret on save keeps the stored one. Members see
the connections, without the client ID, on the **Connections** page. A
connection that a published app uses cannot be deleted.

API: `GET|POST /api/v1/workspaces/{ws}/connections`,
`PUT|DELETE /api/v1/workspaces/{ws}/connections/{id}` with
`{"name", "kind": "snowflake", "account", "oauth_client_id", "oauth_client_secret", "default_role", "default_warehouse", "warehouses": []}`.

**Manifest.**

```yaml
connections:
  - name: warehouse            # must match a registered connection
    kind: snowflake            # "- warehouse" is shorthand for the same

queries:
  - id: revenue_by_region
    connection: warehouse      # omit for Meadow Postgres
    role: FINANCE_ANALYST      # optional: the query picks the role
    warehouse: REPORTING_WH    # optional: else the connection's default
    database: ANALYTICS        # optional
    schema: FINANCE            # optional
    sql: |
      select region, sum(amount_usd) as amount
      from bookings where booked_at >= :since group by region
    args:
      since: { type: date }
```

- **Roles.** The Snowflake integration is created with OAuth scope
  `session:role-any`, so the query's `role` (or the connection's default role,
  or the user's own default) is requested for the session and Snowflake decides
  whether the signed-in user holds it. Meadow never uses a shared service account.
- **Validation** (`meadow validate`, publish, MCP): the connection must be
  declared in `connections:` (kind `snowflake`); `role`, `warehouse`,
  `database` and `schema` are unquoted Snowflake identifiers and only allowed on
  queries with a connection; the SQL must be one `SELECT` or `WITH … SELECT`
  statement (write, DDL, session, `CALL`, `IDENTIFIER()` and `SYSTEM$` keywords
  are rejected outside literals and quoted names); actions cannot target a
  connection. Arguments are declared and coerced exactly like Postgres queries;
  `:name` binds become `?` parameters (`v:field` path syntax is left alone).
  Snowflake SQL is not parsed or typechecked by Meadow.
- **Publishing** fails with a clear error when a declared connection is not
  registered in the workspace (`connection lakehouse is not registered in this
  workspace (Settings > Connections)`), when no warehouse can be resolved, or
  when the warehouse is not in the connection's allowlist.

## AWS target

```
Route 53 ─► CloudFront ─┬─► S3 (OAC)        shell SPA, toolchain, app bundles (immutable, versioned paths)
                        └─► ALB ─► ECS Fargate (meadow-server, ≥2 tasks, private subnets)
                                     ├─► RDS for PostgreSQL (Multi-AZ, IAM auth, encrypted)
                                     ├─► S3 (bundle storage: MEADOW_STORAGE=s3 or Settings > Storage)
                                     └─► Secrets Manager (MEADOW_SECRET, OIDC/Snowflake client secrets, webhook secrets)
```

- Two hostnames: `meadow.example.com` (shell + API) and a separate registrable
  domain for app content (e.g. `meadow-apps.example.net`), so the iframe is
  cross-site. CloudFront serves `/apps/*` and `/tc/*` from S3, with a response
  headers policy or a CloudFront Function setting the CSP.
- ECS tasks run `meadow-server -migrate` as a one-off task before rolling deploys.
- WAF on CloudFront/ALB for rate limiting at the edge. CloudWatch logs and
  metrics come from structured logs.

## Configuration

| Variable | Default |
|---|---|
| `MEADOW_DATABASE_URL` | `postgres://meadow:meadow@localhost:5432/meadow?sslmode=disable` |
| `MEADOW_ADDR` / `MEADOW_CONTENT_ADDR` | `:8080` / `:8081` |
| `MEADOW_PUBLIC_URL` / `MEADOW_CONTENT_URL` | `http://localhost:8080` / `http://127.0.0.1:8081` |
| `MEADOW_SECRET` | dev value; required (≥32 chars) when the public URL is not localhost |
| `MEADOW_STORAGE`, `MEADOW_DATA_DIR`, `MEADOW_STORAGE_PATH` | `local`, `./data`, `$MEADOW_DATA_DIR/bundles` |
| `MEADOW_S3_BUCKET`, `MEADOW_S3_REGION`, `MEADOW_S3_PREFIX` | –, `AWS_REGION` or `us-east-1`, – |
| `MEADOW_S3_ENDPOINT`, `MEADOW_S3_PATH_STYLE` | for R2/MinIO, e.g. `http://127.0.0.1:9000`, `true` |
| `MEADOW_S3_ACCESS_KEY_ID`, `MEADOW_S3_SECRET_ACCESS_KEY` | static keys; default AWS credential chain when unset |
| `MEADOW_CORS_ORIGINS` | extra allowed origins (comma-separated) |
| `MEADOW_OIDC_ISSUER`, `MEADOW_OIDC_CLIENT_ID`, `MEADOW_OIDC_CLIENT_SECRET` | global SSO (per-workspace SSO is configured in Settings) |
| `MEADOW_WEBHOOK_ALLOWLIST` | hosts `call_webhook` may reach |
| `MEADOW_SECRET_<NAME>` | values for `{{secret:name}}` and `request.sign` in webhook actions |
| `MEADOW_WEBHOOK_SIGNING_SECRET` | default HMAC secret for `call_webhook` requests |
| `MEADOW_GIT_WEBHOOK_SECRET` | enables `/hooks/git` |
| `MEADOW_DISABLE_RATE_LIMIT` | turns off all rate limits (tests only) |
| `MEADOW_SEED`, `MEADOW_SEED_PASSWORD` | local seed data |
| `MEADOW_INSECURE_COOKIES` | drop the `Secure` cookie flag (plain-http hosts other than localhost) |
