# Changelog

## Unreleased

### A — Admin UI

- **Settings:** secondary sidebar (Account / Workspace / Instance), deep links, legacy tab redirects, page registry under `web/src/settings/`.
- **Branding:** company branding in `instance_settings`; workspace icon/accent only; public `/api/v1/public/branding`; ColorPicker in UI; invalid colors return 400.
- **Secrets UI:** kind, description, apps_may_use (instance), replace value, edit details (PATCH), instance-admin workspace scope routes.

#### Upgrade notes

- Migration **0036** moves a single consistent workspace `brand_name` (and logo/favicon/colors) to instance `branding`; otherwise defaults apply. Workspace JSON drops `brand_name` and keeps accent/icon migrated from prior logo/primary fields. Re-run is safe. On startup, legacy workspace-scoped logo/favicon objects are copied to `branding/instance/*`.
- Migration **0037** adds `users.is_instance_admin`. On first boot after upgrade, Owners of the **oldest** workspace (by `created_at`) are granted instance admin; set **`MEADOW_INSTANCE_ADMINS`** (comma-separated emails) to grant additional admins on every boot. Workspace Owner role alone no longer implies instance admin. Manage admins under **Settings → Instance → Administrators**.

## 1.7.2 — 2026-10-29

### Fixed
- **Snowflake:** Large truncated partition-0 responses no longer fail after row limits are reached: discard-phase reading skips the rest of `data` under a separate byte budget so trailing fields (including `statementHandle`) can still be parsed. Pending rows when `data` precedes `resultSetMetaData` now honor MaxRows/MaxBytes on flush. Malformed or truncated JSON is reported as an unreadable response instead of `result_too_large`.

### Upgrade notes
- **1.7.0** and **1.7.1** were tagged but never published as container images. Upgrade straight to **1.7.2**. If you skipped those releases, follow the [1.7.0 upgrade notes](#170--2026-10-29) (migrations **0030**–**0035**, vault, email, Snowflake connections).

## 1.7.1 — 2026-10-29

### Fixed
- **Snowflake:** Streaming decode of large first partitions no longer stops inside the `data` array, so `statementHandle` and other fields after `data` are parsed correctly under MaxRows/MaxBytes limits (fixes spurious `invalid statement handle` on common sync queries). Rows are buffered when `data` arrives before `resultSetMetaData`; response bodies on the streaming path are size-limited like the buffered path.

### Upgrade notes
- **1.7.0** was tagged but never published as a container image. Upgrade straight to **1.7.1**. If you skipped 1.7.0, follow the [1.7.0 upgrade notes](#170--2026-10-29) (migrations **0030**–**0035**, vault, email, Snowflake connections).

## 1.7.0 — 2026-10-29

### Added
- **Secrets vault (MDW-98):** Workspace and instance secrets (`0030_vault.sql`); admin API; manifest `secrets:`; webhook `{{secret:}}` resolved at delivery time (not stored in the event outbox).
- **Transactional email (MDW-70):** `after_commit` email steps, `email_outbox`, SMTP dispatcher wired in `meadow-server` (`LISTEN meadow_email`, `email_maintenance` job), workspace/instance admin APIs, Settings → Email, `email_days` retention, `internal/email/smtptest` tests.
- **Snowflake (MDW-44 / MDW-96):** Global connections (`0032`–`0035`), SQL API v2 client (sync/async partitions, typed binds, OAuth PKCE, keypair JWT), instance admin connection API, workspace opt-in, Profile OAuth linking, and mapped runtime errors. See [`docs/snowflake.md`](docs/snowflake.md).

### Security
- Webhook signing secrets and URL `{{secret:}}` values are no longer persisted in plaintext in `meadow.event_outbox`.
- **Review fixes:** workspace email test send uses stored workspace SMTP only (no client `config`); webhook `{{secret:}}` only on manifest placeholders with user-value template injection blocked; stricter anonymous email recipient validation; SMTP egress allowlist on dial; vault `-reseal` with existing secrets; disabled workspace email no longer falls back to instance SMTP; email outbox claims one message per batch with lease checks on completion; sync `call_webhook` resolves `{{secret:}}` via the vault like async delivery.

### Changed
- **Snowflake connections** are instance-level; workspace POST/PUT connection routes are removed. Workspace admins opt in under Settings → Connections with an alias (and optional group gate / role allowlist).
- Undeclared `MEADOW_SECRET_<NAME>` env fallback for webhooks is removed; secrets must be declared in the manifest and stored in the vault.

### Deprecated
- Snowflake **password** authentication is not supported; use **`oauth_user`** (per-user OAuth) or **`keypair`** (service user + instance vault private key).

### Upgrade notes
- Apply migrations **0030** (vault), **0031** (email), and **0032**–**0035** (Snowflake) on startup.
- Run `MigrateConnectionOAuthSecrets` (server startup job) to move legacy sealed OAuth client secrets into the instance vault.
- **Vault:** declare app secrets in the manifest and store values under Settings → Secrets (workspace or instance); webhooks and email resolve `{{secret:name}}` from the vault only.
- **Webhooks:** remove reliance on undeclared `MEADOW_SECRET_*` environment variables; use manifest `secrets:` plus the vault.
- **Snowflake:** existing workspace connections are upgraded automatically by **0032** (global connection row plus workspace grant with the same alias). Review **Settings → Instance connections** when two workspaces had the same connection name (globals may be renamed); re-enable per workspace only if a grant is missing. Only **`oauth_user`** and **`keypair`** auth are supported.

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

- **Fix:** `call_webhook` and the webhook delivery worker honor workspace and organization egress allowlists on outbound dials (same as Snowflake and SMTP).
