# Changelog

## Unreleased

### Added
- **Secrets vault (MDW-98):** Workspace and instance secrets (`0030_vault.sql`); admin API; manifest `secrets:`; webhook `{{secret:}}` resolved at delivery time (not stored in the event outbox).
- **Transactional email (MDW-70):** `after_commit` email steps, `email_outbox`, SMTP dispatcher wired in `meadow-server` (`LISTEN meadow_email`, `email_maintenance` job), workspace/instance admin APIs, Settings → Email, `email_days` retention, `internal/email/smtptest` tests.

### Security
- Webhook signing secrets and URL `{{secret:}}` values are no longer persisted in plaintext in `meadow.event_outbox`.
- **Review fixes:** workspace email test send uses stored workspace SMTP only (no client `config`); webhook `{{secret:}}` only on manifest placeholders with user-value template injection blocked; stricter anonymous email recipient validation; SMTP egress allowlist on dial; vault `-reseal` with existing secrets; disabled workspace email no longer falls back to instance SMTP; email outbox claims one message per batch with lease checks on completion; sync `call_webhook` resolves `{{secret:}}` via the vault like async delivery.

### Deprecated
- Undeclared `MEADOW_SECRET_<NAME>` env fallback for webhooks is removed; secrets must be declared in the manifest and stored in the vault.

Screenshots under `docs/screenshots/` were not updated in this PR (agent constraint).

### Added (Snowflake — MDW-44 / MDW-96)
- Global connections (`0032`–`0034`), SQL API v2 client (sync/async partitions, typed binds, OAuth PKCE, keypair JWT), instance admin connection API, workspace opt-in, Profile OAuth linking, and mapped runtime errors. See [`docs/snowflake.md`](docs/snowflake.md).

### Changed (Snowflake)
- Connections are instance-level; workspace POST/PUT connection routes removed. Webhook undeclared `MEADOW_SECRET_*` env fallback removed (use vault + manifest `secrets:`). Vault landed in `0030_vault.sql`.

### Upgrade notes
- Apply migrations **0030** (vault), **0031** (email), **0032**–**0035** (Snowflake) on startup.
- Migrate OAuth client secrets with the server migration job (`MigrateConnectionOAuthSecrets`).
- Existing workspace connections are upgraded automatically by **0032** (global connection row plus workspace grant with the same alias). Review **Settings → Instance connections** for renamed globals when two workspaces had the same connection name; re-enable only if a workspace grant is missing.

## 1.6.0 — 2026-10-29

- **Data retention (MDW-26):** Instance setting `retention` (Settings → Data retention) for platform events, webhook delivery log, and audit history. Defaults: events 90 days, webhook deliveries 30 days, audit from `MEADOW_AUDIT_RETENTION_DAYS` (365). Daily batch purge under the cluster retention job; migration `0028` adds prune indexes and optional SCIM token expiry.
- **Secret rotation (MDW-5):** `MEADOW_PREVIOUS_SECRET` (not `MEADOW_SECRET_PREVIOUS`, which collides with per-action webhook env names) keeps sealed blobs decryptable until `-reseal`; JWT/SSO/signed file URLs accept the previous key only for `MEADOW_PREVIOUS_SECRET_TTL` (default 15m) after each process start (`0` disables previous-key verify). Versioned sealed blobs are written only during overlap or `-reseal` (legacy format otherwise). `meadow-server -reseal` re-encrypts IdP secrets, connections, instance settings, and Google directory credentials under the current key. Webhook overlap via `*_PREVIOUS` env vars. Optional SCIM token expiry. Runbook in README and [`docs/hosting/operations.md`](docs/hosting/operations.md).
- **SSO:** Optional **groups claim** on workspace OIDC config syncs `source=oidc` group memberships on sign-in (Entra object IDs or Okta group names); local, SCIM, and Google-synced groups are untouched. In-process OIDC issuer tests cover the login flow, PKCE/state/nonce, JIT, require SSO, and group sync.
- **Google Workspace directory sync:** Settings card and `GET/PUT/POST …/directory-sync` API sync users and groups via the Admin SDK (service-account JSON sealed at rest, domain-wide delegation). Cluster job `directory_sync` runs every 30 minutes by default.
- **SCIM:** PATCH bodies accept Entra-style `Operations` or lowercase `operations`.
- **Docs:** SSO runbooks for Entra ID, Okta, and Google Workspace in [docs/sso.md](docs/sso.md) and the README.
- **Upgrade:** Migrations `0027`–`0029` apply on startup (`0027` OIDC groups claim + directory sync tables; `0028` retention/SCIM expiry indexes — `events(created_at)` is **not** built `CONCURRENTLY`, which can briefly block writes on very large `meadow.events` tables; `0029` adds `users.directory_suspended` for Google-driven suspension). After changing `MEADOW_SECRET`, run `meadow-server -reseal` before removing `MEADOW_PREVIOUS_SECRET`. **Rollback:** after `-reseal`, do not downgrade to ≤1.5.x without restoring the old secret and re-entering stored secrets; rotate only when all instances are upgraded.

## 1.5.0 — 2026-10-25

- **Security:** Workspace and organization allowlists cannot name private, link-local, loopback, CGNAT, or other non-routable addresses, or `localhost`. Only the env bootstrap and the instance list may. A hostname that resolves to one of those addresses (a Docker service name, a LAN host) is refused unless that IP is listed there.
- **Upgrade:** `MEADOW_EGRESS_ALLOWLIST`, when set, still constrains `call_webhook`. Hosts that are not on that list or the instance egress list fail. Egress is no longer editable per workspace or organization. Saved workspace or organization egress rows are ignored.

## 1.4.5 — 2026-10-24

- **Fix:** SDK `files.save` / `files.open` no longer send a custom upload header that failed CORS preflight from the content origin; the filename is passed as a `filename` query parameter (the runtime API still accepts the legacy header).
- **Fix:** Settings → Telemetry **Update now** returns immediately after the pre-update backup, triggers Watchtower in the background, and shows in-panel progress while polling for the restart.

## 1.4.4 — 2026-10-24

- **Fix:** SDK file delivery (`files.save` / `files.open`) accepts CSV and JSON when the declared `Content-Type` and filename extension match, even though byte sniffing reports generic `text/plain`. Binary types (PDF, PNG) still require a matching sniff. CSV is stored and served as `text/csv; charset=utf-8`.

## 1.4.3 — 2026-10-24

- **App SDK file export:** `files.save` and `files.open` (and `saveFile` / `openFile`) upload bytes through the runtime API and hand a signed shell-origin URL to the parent for download or inline viewing — reliable PDF/CSV export from sandboxed app iframes.
- **Admin updates:** **Check for updates** on Settings → Telemetry runs an immediate registry version check (`POST /api/v1/admin/update/check`), even when automatic checks are disabled; throttled to one forced check per 10 seconds.

## 1.4.2 — 2026-10-23

- **Shell:** Removed the per-app toolbar above running apps (in-tab and focus mode). The iframe uses the full content area. App actions (pin, manifest, reload, open in focus mode) live in the top bar ⋮ menu when an app tab is active, the tab context menu, the command palette (⌘K), and a hover control in focus mode (Esc exits focus).

## 1.4.1

- **Fix:** MCP OAuth access tokens are no longer bound to a single workspace chosen at consent. Tokens follow the signed-in user's RBAC in whichever workspace the client targets (for example the MCP `workspace` argument). Re-consent still revokes prior tokens for that client and updates granted scopes. Personal access tokens keep optional per-workspace binding.

## 1.4.0

- **App slugs per workspace:** the same manifest slug (e.g. `crm`) can be published into multiple workspaces. Imports resolve only within the importer's workspace. Each app's content path is stored at first publish (`/apps/{slug}/` for the first app with that slug, `/apps/{workspace}/{slug}/` for later ones) and never changes. Migrations `0022`, `0023`.
- **Fix (all-in-one image):** admin `psql` during first boot and auth migration connects via the Postgres socket in `PGDATA` (`-h "$PGDATA"`), not `/run/postgresql`, so fresh and upgraded data dirs start correctly.

## 1.3.3

- Tagged in git only; **no container image was published** (release smoke failed on a fresh data dir because admin `psql` used the wrong Unix socket). The intended 1.3.3 changes ship in **1.4.0** above and below.
- Self-hosted backup and restore runbook: [`docs/hosting/backup-restore.md`](docs/hosting/backup-restore.md) (what to copy, cron example, restore steps, rollback, quarterly drill, `MEADOW_SECRET` loss). Optional [`scripts/backup.sh`](scripts/backup.sh) helper.
- `meadow-server -repair` recreates per-app Postgres roles, RLS policies, grants, and import privileges from live manifests (for logical restores).
- **Security (all-in-one image):** embedded Postgres no longer uses default `trust` in `pg_hba.conf`. Fresh installs use `initdb --auth-local=peer --auth-host=scram-sha-256` with `password_encryption=scram-sha-256`. Role passwords are stored under `/data/postgres/` (`.meadow_pw`, `.backup_pw`, `.postgres_pw`, mode `0600`). **Update now** backups use a dedicated `meadow_backup` role (`BYPASSRLS`, `pg_read_all_data`) via `MEADOW_BACKUP_DATABASE_URL` instead of the Postgres superuser. Existing `/data` volumes are migrated idempotently on start.

## 1.3.2

- **SSO email domains:** admins can configure multiple domains per workspace (newline-, comma-, or whitespace-separated in the settings textarea). Values are normalized (trimmed, lowercased, leading `@` stripped, deduped) with a clear error per invalid domain. Legacy rows that stored several domains in one database value are split on upgrade (migration `0021`).

## 1.3.1

- Fix **Update now** pre-update `pg_dump` when app tables use `FORCE ROW LEVEL SECURITY`: backups use `MEADOW_BACKUP_DATABASE_URL` (or `MEADOW_ADMIN_DATABASE_URL`) instead of the runtime database URL.
- Release scripts: `build-aio.sh` honours `DOCKER` (same as `release.sh`); smoke-test temp data dir is world-executable so container Postgres can use `/data`, with root-owned cleanup via `alpine` when needed.
- All-in-one image exports a local Postgres superuser URL for backups by default.
- `pg_dump` failures return a clear JSON error message to the admin UI (secrets redacted).

## 1.3.0

- Structured JSON or text logs (`MEADOW_LOG_FORMAT`) with per-request `request_id` (`X-Request-Id`), access lines (method, path, route template, status, duration, user and app when known), and redaction of secrets in log helpers.
- Prometheus metrics at `GET /metrics` when `MEADOW_METRICS=on`, optionally protected with `MEADOW_METRICS_TOKEN`; HTTP, app query/action, DB pool, job, readiness, and build-info series.
- Grafana dashboard and Prometheus alert rules under `docs/hosting/observability/`.
- Canonical release pipeline: `scripts/release.sh` and `make release` (vet, test, aio build, container smoke test, optional `PUSH=1` for all image tags).
- Single-host guide: [`docs/hosting/single-host.md`](docs/hosting/single-host.md) (all-in-one Compose, bind-mounted `data/`, Watchtower, migration from `docker run`).

## 1.2.0
