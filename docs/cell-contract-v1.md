# Cell contract v1

Core owns this contract. In core it lives at `docs/cell-contract-v1.md`; cloud keeps an identical copy at `docs/cell-contract-v1.md`.
All of it is active only when `FLUTICS_CELL_MODE=true` (default false). With cell mode off these routes return 404.

Types: OrgID = uuid. OrgSlug = `^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$`, not in reserved {www, login, docs, demo, app, api, mcp}. OrgStatus = active | suspended. Meter = vcpu_seconds | db_storage_gb_hours | db_io_gb_written | object_storage_gb_hours | egress_gb | peak_concurrency.

## App content hosts

Set `FLUTICS_CONTENT_BASE_DOMAIN` (bare domain, different registrable domain from `FLUTICS_CELL_BASE_DOMAIN`). Route `*.{FLUTICS_CONTENT_BASE_DOMAIN}` to the content listener (`FLUTICS_CONTENT_ADDR`) with `Host` preserved; `{org}.{FLUTICS_CONTENT_BASE_DOMAIN}` serves that org's apps. Without it published apps do not open.

## A. Cell-admin API (control plane → cell)

Base `https://<cell-internal-host>/_cell/v1`. Auth: `Authorization: Bearer <token>`; cell compares (constant time) the SHA-256 of the token with `FLUTICS_CELL_ADMIN_TOKEN_SHA256` (hex). Missing/wrong → 401 `{"error":"unauthorized"}`. JSON only. Errors: `{"error":"<code>"}` with codes unauthorized, not_found, invalid_slug, conflict, quota_exceeded, job_active, bad_request.
- `PUT /orgs/{slug}` body `{"id":"<OrgID>","name":"<1..100 chars>"}` → 200 Org. Idempotent: same id+slug again → 200 unchanged; slug exists with different id → 409 conflict.
- `GET /orgs` → 200 `{"orgs":[Org...]}` sorted by slug.
- `GET /orgs/{slug}` → 200 Org | 404.
- `POST /orgs/{slug}/suspend`, `POST /orgs/{slug}/resume` → 200 Org (idempotent). Suspended org: all its user/API/MCP requests → 403 `{"error":"org_suspended"}`.
- `POST /orgs/{slug}/deprovision` → 204. Deletes org tenant data on the cell (idempotent). Control plane calls this before soft-deleting the org directory row.
- `POST /orgs/{slug}/rotate-dek` → 204. Rotates the org data encryption key (DEK), re-seals org secrets at rest, retires the prior DEK. Idempotent; second call is safe.
- `POST /kek/rewrap` → 200 `{"rewrapped":<count>}`. Re-wraps all current org DEKs with `FLUTICS_CELL_MASTER_KEY` after KEK rotation (set `FLUTICS_CELL_MASTER_KEY_PREVIOUS` to the old key during overlap). Does not rewrite secret plaintext.
- `GET /orgs/{slug}/quotas` → 200 `{"limits":{...},"usage":{...}}`. Each side has `workspaces`, `apps`, `users`, `storage_bytes` (int64). Null/absent DB limits use cell defaults (10 workspaces, 50 apps, 50 org members, 10 GiB storage). `0` = unlimited.
- `GET /orgs/{slug}/access-grants` → 200 `{"grants":[AccessGrant...]}`. Read-only list of `flutics.access_grants` for the org (RLS). Unknown slug → 404. Each grant: `id`, `scope_type` (`org`|`workspace`|`folder`), optional `scope_id`, `subject_type` (`user`|`org_group`|`group`), `subject_id`, `role_id`, `role_name`.
- `GET /orgs/{slug}/groups` → 200 `{"groups":[OrgGroup...]}`. Read-only org groups with members. Each group: `id`, `name`, `slug`, `description`, `source`, optional `external_id`/`synced_at`, `created_at`, `members` (`[{id,name}]`). Unknown slug → 404.
- `GET /orgs/{slug}/roles` → 200 `{"roles":[OrgRole...]}`. Read-only org role catalog (built-in and custom). Each role: `id`, `name`, `description`, `builtin`, `permissions` (`[string]`). Unknown slug → 404.
- `GET /orgs/{slug}/effective-grants` → 200 `{"grants":[EffectiveGrant...]}`. Grants expanded per user: direct user grants plus grants held through group or org-group membership. Each row: `user_id`, `scope_type`, optional `scope_id`, `role_id`, `role_name`, `via` (`user`|`group`|`org_group`), optional `via_id` (the group id). Unknown slug → 404.
- `PUT|PATCH /orgs/{slug}/quotas` body partial `{"workspaces", "apps", "users", "storage_bytes"}` (any subset) → 200 same shape as GET. Negative values → 400.
- `POST /orgs/{slug}/sample-stack` body `{"skip_inbox":<bool>}` → 200 SampleStackJob. The control plane records install progress on the cell; the cell does not seed or publish apps. If the latest job is `queued`, or `running` for less than one hour, the same row is returned unchanged. A `running` job older than one hour is marked `failed` with a stale note so a crashed runner cannot block forever. Otherwise a new `queued` job is inserted. Effective `skip_inbox` is the body value or true when the org Default workspace has a non-empty `meta_webhook` workspace secret or a Meta account binding (`flutics.meta_accounts`). Unknown org → 404.
- `GET /orgs/{slug}/sample-stack` → 200 SampleStackJob | 404 when none.
- `PATCH /orgs/{slug}/sample-stack` body `{"status":"running"|"done"|"failed","log":"<text to append, optional>"}` → 200 SampleStackJob. Allowed transitions: `queued`→`running`, `running`→`running` (append log only; `started_at` unchanged), `running`→`done`|`failed`; everything else → 409 `job_active`. Invalid status → 400. Sets `started_at` on the first `queued`→`running`, `finished_at` on `done`|`failed`. Appended log is trimmed to the last 64 KiB (UTF-8 safe).
- `PUT /orgs/{slug}/directory-users` body `{"email","account_id","org_role"}` → 204. Provisions the cell directory user (same upsert as session handoff). Idempotent for the same email/account. 409 `quota_exceeded` when org member cap is full.
- `GET /meters?after=<cursor>&limit=<1..1000, default 500>` → 200 `{"events":[MeterEvent...],"next":"<cursor>"}`. Cursor is an opaque string (core uses the last event's bigint id as decimal). Empty `after` = from start. Events are append-only and never mutated; cloud dedupes by `id`.
- `GET /health` → 200 `{"cell_id":"<FLUTICS_CELL_ID>","version":"<core version>","orgs":<count>}`.
Org = `{"id","slug","name","status","created_at"}` (RFC 3339 UTC). SampleStackJob = `{"status","skip_inbox","log","started_at","finished_at"}` (`started_at` and `finished_at` are RFC 3339 UTC or null). MeterEvent = `{"id":"<int64 as string>","org_id","meter","value":<float64 ≥0>,"window_start","window_end"}`.

## B. Signed org session handoff (login → cell)

1. login.flutics.com authenticates the account (passkey), user picks an org, cloud mints a compact JWS, alg `EdDSA` (Ed25519), header `kid`.
2. Browser is redirected to `https://{org}.{FLUTICS_CELL_BASE_DOMAIN}/_cell/v1/session/handoff#t=<jws>`; a tiny page POSTs it to `/_cell/v1/session/handoff` (form field `t`), so the token never hits access logs.
3. Claims (all required): `iss` = `FLUTICS_CP_ISSUER` (e.g. `https://login.flutics.com`), `aud` = `https://{org}.{FLUTICS_CELL_BASE_DOMAIN}`, `sub` = account id (uuid), `email`, `org` = OrgSlug, `org_id` = OrgID, `iat`, `exp` (exp − iat ≤ 60 s), `jti` (uuid).
4. Cell verifies: signature against `FLUTICS_CP_PUBLIC_KEYS` (JSON `{"<kid>":"<base64url raw 32-byte ed25519 pubkey>"}`), iss, aud equal to the request Host's org URL, exp with ≤30 s skew, org/org_id match an active org, jti unused (store jti until exp; reuse → 401). Then upsert user by email and org membership, mint the cell's normal session cookie scoped to that org host, 303 to `/`.
5. In cell mode a session is bound to one org; a request whose Host org ≠ session org → 401.

## C. Meter events (cell → control plane, pull)

Core records usage per org into an append-only table and exposes it via `GET /meters` (A). v1 emits at least: `vcpu_seconds` (request + query/action wall time × 1, per minute window), `db_storage_gb_hours` (per org app-schema size, hourly sample), `egress_gb` (response bytes, per minute window). Other meters may emit zero. Core never rates or prices.

## D. Connections broker (cell ↔ control plane)

One provider app (Meta, GitHub) serves all cells; the control plane holds its credentials.

**Cell → control plane.** `<control-plane origin>/integrations/{provider}/…` with `Authorization: Bearer <JWS>`: the org assertion cells already sign for the org API (alg `EdDSA`, `kid` = `cell_id`, lifetime ≤ 60 s, `aud` = `FLUTICS_CP_ISSUER` without a trailing slash, `sub` = the acting user id, `org`, `org_id`, single-use `jti`) plus `body_sha256` = hex SHA-256 of the raw request body (empty body included). `perms` per route: `POST connect`, `GET connections`, `POST disconnect` → `integrations:manage`; `POST messages` → `integrations:send`; `POST source` → `integrations:source`; `POST status` → `integrations:status`. Errors: `{"error":"<code>"}`.

**Control plane → cell.** `POST /_cell/v1/integrations/events`, `Authorization: Bearer <JWS>` signed with a key in `FLUTICS_CP_PUBLIC_KEYS`. Header: alg `EdDSA`, `kid`, `typ` = `flutics-cell-request+jwt`. Claims: `iss` = `FLUTICS_CP_ISSUER`, `aud` = `cell:<FLUTICS_CELL_ID>`, `cell_id`, `org`, `org_id`, `body_sha256`, `iat`, `exp` (≤ 60 s, 30 s skew), `jti` (uuid, single use). Body `{"provider","org","org_id","account_id","delivery_id","event":{}}`; `org` and `org_id` must equal the claims and name an active org. Delivery is at least once and repeats `delivery_id`; the cell deduplicates. A retry is signed anew with a new `jti`: the cell spends a `jti` before it handles the event.
Answers: 204 stored; 401 bad signature, claim, body hash or reused `jti`; 403 unknown or inactive org; 413 body over 5 MiB; 501 `unsupported` when the cell has no handler for the provider; 500 not stored. The control plane treats every non-2xx as not delivered.

A cell handles `meta` events without configuration beyond the cell identity: it delivers each verified event to every installed app of the org whose manifest declares `integrations: [{provider: meta, action}]`, deduplicated by `delivery_id` (`flutics.integration_events`), as a hook action with `{account_id, delivery_id, event}`. The app routes by `channels.external_account_id` or any other of its data. An app that also declares `permissions: [integrations:send]` sends a DM through `POST /integrations/meta/messages` (cell → control plane, `integrations:send` and the body hash), exposed to the app at `POST /api/v1/w/{ws}/apps/{slug}/integrations/meta/messages`; no Meta token leaves the control plane. The same app token starts and inspects connections: `POST …/integrations/meta/connect` (→ `{url}`), `…/connections` (→ `{connections:[{account_id,name}]}`, `GET connections` at the broker, `integrations:manage`) and `…/disconnect`; connect, connections and disconnect need an organization administrator. The cell binds an account that appears after a workspace's connect to that workspace (`flutics.meta_accounts`; accounts listed when the flow started are never claimed) and refuses send and disconnect for other workspaces' accounts. The `github` handler is registered when the cell can call the control plane.

