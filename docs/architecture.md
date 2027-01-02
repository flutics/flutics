# Architecture and runtime

How Flutics runs apps, stores data and scales out. Operators tuning a deployment should also read [operations](operations.md) and the [hosting guides](hosting/README.md).

## Architecture

```
 browser ──► :8080 shell origin ─ React/antd SPA, /api/v1, /scim/v2, /sso, /hooks/git
    │                 │
    │ iframe          └── Go server ── pgx ──► Postgres
    ▼                                          ├─ flutics.*            platform tables
 :8081 content origin ─ /w/{ws}/apps/{slug}/    ├─ app_{id}           one schema per app
   strict CSP, import map, /tc/{toolchain}/?v=   ├─ exports_app_{id}   versioned export views
   (build id in manifest; immutable cache)     │
   app.js bundles                               ├─ role app_{id}_own  owns app DDL (publish hooks)
                                                └─ role app_{id}_rt   per-app runtime role
```

**Publishing.** `POST /api/v1/w/{ws}/apps/publish` (same handler at `POST /api/v1/workspaces/{ws}/apps/publish` for older clients; multipart:
manifest, bundle) validates the manifest (YAML → typed model with unknown keys
rejected at every level, including a YAML path in the error; SQL parsed with
the Postgres parser; one SELECT per query, no DDL, no schema-qualified names, no
unsafe functions), diffs it against the live version, and applies the plan in
one transaction: schema `app_{id}`, tables, RLS policies, export views and
grants. Existing export views are updated with `CREATE OR REPLACE` (unchanged
definitions skip DDL, unless the view is missing; when hooks or migrations
run, export views nothing depends on are recreated). A publish that would
cascade away another app's view fails. Without `force`, dropping or
incompatibly changing an imported view fails and names the importers. A view is dropped and recreated only when its
contract changes or a table it reads is dropped, renamed or loses or retypes a
column, never with `CASCADE`, so the publish fails if another app's view depends
on it. Destructive steps (drop/retype column, drop table)
are refused with 409 unless `force` is set. `dry_run` (or `flutics publish --dry-run`) returns the plan
without applying it, including when the plan is destructive. Every query is then prepared against the migrated schema
so type errors fail the publish. Concurrent publishes of the same slug serialize on a transaction lock and reject stale plans with **409**; a not-yet-published manifest `version` older than the newest release is rejected (already-published versions auto-bump). Failed applies record `app.publish` audit rows with `from_version`, `to_version`, and the error. The bundle goes to storage (see
[Storage](#storage)) and the version is registered.

**App links.** App slugs are unique per workspace (the same `crm` slug may exist in several workspaces). Catalog responses (`GET /api/v1/w/{ws}/apps`, `GET …/apps/{slug}`, publish results) include **`url`**: the shell link users open (`https://<shell>/w/<workspace>/apps/<slug>`). In **cell mode**, `<shell>` is the org’s public host (`https://{orgSlug}.{baseDomain}`), not `FLUTICS_PUBLIC_URL` or the content domain. Apps with anonymous public access also include **`public_url`** (`https://<shell>/p/<workspace>/<slug>`). **`content_url`** is the iframe on the content origin (`FLUTICS_CONTENT_URL` + `/w/{workspace}/apps/{slug}/`). Runtime calls from the iframe use the same shape on the API origin: `/api/v1/w/{workspace}/apps/{slug}/…` (queries, actions, uploads). Unscoped app URLs are not served. Do not give `content_url` to end users as a browser link (MCP clients should share `url` or `public_url` only).

**Runtime.** Queries and actions run in a transaction that sets
`flutics.user_id`, `flutics.user_email` and `flutics.groups` with `set_config`,
and run app SQL as `app_{id}_rt`. Publish-time DDL and hook SQL run as a separate
`app_{id}_own` role that owns the app's tables, sequences and functions; the runtime role owns nothing and can only reach its own
schema plus granted export views, and RLS policies call
`current_user_id()` / `has_group()`. App SQL runs inside
functions in the `flutics_exec` schema that the app's role owns (`SECURITY DEFINER`)
and only the server may call. Postgres refuses every role change there, so a trigger,
default or policy left by a hook cannot get back to the server's role. Settings are
restored before the server's own SQL, and a connection that ran app SQL is reset
before it returns to the pool. Arguments are typed, bound as parameters,
and limited (rows, statement timeout, per-user rate limits).

App tables include Flutics-managed `updated_by`, `deleted_at` and `deleted_by`
columns. A permitted `delete_data` action issues a real `DELETE`, which a
security-definer trigger turns into an archive; reads and exports hide archived
rows. The daily system purge (off by default on hosted cells, see below) physically removes archived rows after a fixed
30-day retention window, deleting FK children before parents so `ON DELETE
RESTRICT` relationships are respected. A row is removed only when every
referencing row is also past retention or gone, including indirect references
through expired intermediates, so `ON DELETE CASCADE` never reaches a live
row. The purge locks expired rows first, so a reference added meanwhile counts
too; if it cannot get a lock within five seconds it skips that app until the next
day. Rows of a table without `deleted_at` always count as live. Archived rows in
different tables that reference each other in a circle with `on_delete: restrict`
are never removed: Postgres refuses, the purge logs the error, and
`would_delete` still counts them. Run `flutics-server -purge-count` for a read-only, per-workspace report of
how many archived rows would be removed versus kept because a live or still-
retained row references them (directly or transitively)
(`would_delete`, `kept_referenced`, `oldest_deleted_at`). It runs no migrations.
On a self-hosted instance the scheduled job purges every app. On a **hosted cell**
(`FLUTICS_CELL_MODE`), the scheduled purge is **off by default**; set
`FLUTICS_CELL_DELETED_PURGE=true` when you want the daily job to hard-delete
expired archived rows for every active org. `-purge-count` always shows what
would be removed. Republish upgrades existing tables by removing `FORCE ROW LEVEL
SECURITY` (the restricted app role remains subject to RLS); this lets the
trigger stamp archives while keeping purge access system-only.
At startup the server applies the same upgrade to every published app, serialized
by a cluster advisory lock; an app that cannot be upgraded is logged and retried
on the next start rather than blocking startup.

**Transaction actions** (`kind: transaction`) run ordered read-only
**assertions** (single `SELECT` each, `FOR UPDATE` allowed), then ordered
**mutations** (`sequence.next`, `insert` with optional `into` to capture the new
row `id`, `update`, `delete`) in one transaction. In `insert` mutations,
optional action args bound to omitted `:name` placeholders are left out of the
column list. Insert and update values may use `$user_id` or `$user_email` (the signed-in identity, not an action argument). In `update` mutations, `:arg` placeholders for optional action
arguments that were omitted (including JSON `null`) are left out of the `SET`
clause so the column is unchanged—e.g. `move_issue` without `sprint_id` for
backlog issues. An `update` or `delete` mutation may set `optional: true` so
zero matching rows are OK (e.g. completing no active sprint before starting the
next). Table `hooks:` runs idempotent SQL on every publish (functions,
triggers). Failed assertions return HTTP 422 with a stable
`detail.code` / `detail.assertion`. API errors use
`{"error":{"code","message"}}` (for example `403 forbidden` when RLS blocks an
update but the row exists, `404 not_found` when it does not; constraint
violations are `409 conflict` or `422 unprocessable_entity`). Optional
`require:` on any action kind limits callers to a workspace group slug (same as
`has_group()`), including imports (checked with the caller's groups in the
exporter workspace), schedules, event subscriptions, queue delivery, and CSV
import—not only transactions. `sequences:` declares gap-free
numbering masks (`INV-{0000}`). An optional `audit:` block writes a
custom event type to the transactional outbox in the same commit. Pass
`Idempotency-Key` on `POST …/actions/{id}` to replay a completed run
without re-executing (24 h retention). **`state_machines:`** compile transition
graphs; use a `transition` mutation (`machine`, `row`, `event`) to move enum
state under lock. **`after_commit:`** enqueues signed webhooks on the same
outbox (delivered after commit; retried over about 7.5 hours with a stable `Flutics-Delivery` id, then dead-lettered; `optional: true` skips a step whose secret is unset; workspace admins
can `POST …/events/outbox/{seq}/retry`). See [`plans/transactions.html`](../plans/transactions.html).
`scripts/test-transactions-docker.sh` runs compose and the transaction tests.

**Apps in the browser.** The shell embeds each app in an iframe on a separate
origin (`FLUTICS_CONTENT_URL`, `127.0.0.1:8081` locally) with
`sandbox="allow-scripts allow-same-origin allow-forms …"`; because it is a
different site, `allow-same-origin` gives the app no access to the shell's
cookies or DOM. The host page sets a nonce CSP (`connect-src` = API only,
`frame-ancestors` = shell only) and an import map that points React, antd,
icons, dayjs, i18next, react-i18next and `@flutics/sdk` at one shared toolchain build. The shell hands
the app a 5-minute HS256 app token over `postMessage` (`aud=app:{id}`), the SDK
refreshes it before expiry, and the runtime API accepts it only for that app's
queries and actions (CORS: content origin only, no credentials). **Focus mode**
(`/w/{workspace}/apps/{slug}/focus`, including “open in new tab”) runs the app
full-screen with the same `postMessage` handshake as an in-tab app; pin,
manifest, reload, and focus links are in the top-bar app menu, tab context menu,
and command palette (Esc exits focus). Apps can sync client routes with
the shell URL (`/w/{workspace}/apps/{slug}/…`) via `@flutics/sdk` (`navigateApp`,
`Link`, `useAppRoute`); see `skills/flutics-app-builder/SKILL.md`. **Exports and downloads**
use `files.save` / `files.open` in `@flutics/sdk`: the app uploads bytes to the
runtime API, Flutics returns a short-lived signed URL on the shell origin, and the
shell performs the download or `window.open` (sandboxed iframes cannot reliably
save files themselves). Allowed types are PDF, PNG, CSV (`text/csv; charset=utf-8`),
and JSON; CSV and JSON are matched from the declared `Content-Type` and filename
when bytes sniff as plain text. Shell chrome (sidebar,
tabs, catalog, settings, command palette, and similar) uses real `<a href>` /
React Router links so modifier-clicks and “open in new tab” work natively.

**Identity and access.**
- Local accounts: argon2id; sessions in an httpOnly, Secure, SameSite=Lax cookie,
  plus a CSRF token header and an Origin check on unsafe methods.
- **Admin-issued password reset:** an instance administrator can create a
  one-time reset link for any local account from **Users → ⋯ → Reset password**
  (`POST /api/v1/admin/users/{id}/password-reset`, instance administrators
  only). The target does not have to belong to the current workspace: the
  password unlocks a login identity that may hold Owner or Admin authority in
  another workspace, so workspace administrators cannot issue resets. The
  response is
  `{"url": "<shell>/reset-password?token=…", "expires_at": …}`; the raw token is
  never stored and never returned again. Links expire after 60 minutes, work
  once, and issuing a new link invalidates the previous unused one. The user
  opens `/reset-password?token=…`, sets a new password, and is sent to sign-in.
  Redeeming the link (`POST /api/v1/auth/password-reset`, checked first with
  `POST /api/v1/auth/password-reset/verify`) sets the password and revokes every
  session, personal API token and OAuth grant for that user. SCIM, SSO and Google
  directory users are managed by the identity provider and return 409. Both
  public endpoints share the `POST /api/v1/auth/*` rate limit, and invalid or
  expired tokens return a generic 400 that does not reveal whether an account
  exists.   Issuing and redeeming are audit-logged (`user.password_reset`,
  `user.password_set`) without the token.
- **User data export and anonymization (instance administrators):**
  `GET /api/v1/admin/users/{id}/export` streams a zip of platform-held data for
  one user (profile, memberships, API token metadata, related audit rows, and
  rows in manifest-declared app tables where a `user`-typed column matches).
  `POST /api/v1/admin/users/{id}/anonymize` revokes sessions and tokens, removes
  workspace memberships, replaces PII on the user row, scrubs that email from
  audit metadata, and returns a report of app tables that still reference the user
  id for follow-up in the owning apps. Both routes are audited (`user.export`,
  `user.anonymize`).
- **Forgot password:** the sign-in page links to `/forgot-password`. The user
  enters an email and `POST /api/v1/auth/password-reset/request` always answers
  `{"ok": true}`, whether or not the address exists, is IdP-managed, or the
  instance has mail. For an active local user and a configured sender (the
  workspace or instance `from_address`), it queues a mail through the email
  outbox with a link that works the same way as the admin-issued one (60 minutes,
  single use, replaces the previous link) and is redeemed on `/reset-password`.
  The work runs after the response so timing does not show whether the address
  exists. It never replaces a live admin-issued link, counts against the
  workspace's daily mail quota, and the link sits in the email outbox body until
  its retention window ends (it is dead after 60 minutes). Each request is audited
  as `user.password_reset` with `via: self_service`. Limits: the `POST /api/v1/auth/*` per-IP limit plus two requests per
  address per hour. Cell mode does not send mail (organizations sign in through
  the control plane).
- Unauthenticated visits to workspace routes redirect to `/login?next=<path>` on
  a standalone instance; password and SSO sign-in return to `next` when it is a
  safe same-origin path (SSO stores `next` in signed OIDC state). Open redirects
  are rejected. In **cell mode**, org hosts never show local passkey/password login:
  unauthenticated HTML `GET`s `302` to `FLUTICS_CP_ISSUER` (`login.flutics.com`)
  with `?org=<slug>&return=<path>`, APIs return `401` JSON, and after control-plane
  sign-in the handoff JWS may carry `return` to land on the original path.
- OIDC SSO: one instance-wide provider (Settings → Instance → Single sign-on & SCIM, or `platform.yaml`) signs people in for every workspace at `/sso/_/login`, falling back for workspaces that still have their own provider. PKCE, state, nonce; JIT provisioning; optional "require SSO". Optional **groups claim** (ID token array claim, usually `groups`) updates `source=oidc` group memberships on sign-in; local, SCIM, and Google directory groups are never modified. **IdP group rules** map a directory group to a workspace and role, are re-evaluated on sign-in, SCIM changes and `flutics apply`, and revoke only memberships they created — manual grants and groups survive. Instance-wide **SSO email domains** drive `POST /api/v1/auth/discover` on the sign-in page (domain-only; rate-limited with other `POST /api/v1/auth/*` routes). OIDC discovery and token exchange apply the same private/loopback/link-local address blocklist as outbound webhooks. See [docs/sso.md](sso.md).
- **Google Workspace directory sync** (Settings → Workspace → SSO & SCIM): service-account JSON
  with domain-wide delegation syncs users (Member role) and groups (`source=google`);
  removed or suspended Google users are suspended in Flutics with sessions and tokens
  revoked. API: `GET/PUT /api/v1/workspaces/{ws}/directory-sync`, `POST …/directory-sync/run`.
- Public apps at `/p/<workspace>/<app>` load the content-origin iframe via
  `GET /api/v1/public/shell-config` (no login) and mint an anonymous app token
  over `postMessage` (`flutics:init` with `api_url`).
- **Multi-tenant cells** (`FLUTICS_CELL_MODE`): each org’s instance IdP, SCIM tokens,
  and IdP groups are isolated by `org_id`. Passkeys enroll and sign in only on the
  control-plane login host (`FLUTICS_CP_ISSUER`); org hosts redirect unauthenticated
  browsers there (`central_login_url` + `org_slug` in `GET /api/v1/public/shell-config`).
  SCIM and per-org OIDC still run on the org host (`{slug}.{base}`) or under
  `/orgs/{slug}/sso` and `/orgs/{slug}/scim/v2`; OIDC redirect URLs follow that
  request origin. `FLUTICS_OIDC_*` bootstrap env vars apply only when cell mode is off.
  Session cookies resolve through `lookup_session_by_hash` without a broad read bypass
  on `users` or `sessions`. Each org gets a `Default` workspace (slug `default`) at cell
  provision, owner handoff, and on cell boot (idempotent backfill). The shell avoids 404
  loops by opening the first workspace the user can access when `default` is missing.
- SCIM 2.0 `/scim/v2/Users` and `/Groups` with an **instance-wide** bearer token
  (`POST /api/v1/admin/identity/scim-tokens`) that provisions the whole directory;
  workspace-bound tokens still provision one workspace. Works with Microsoft Entra ID,
  Okta, or any SCIM 2.0 directory. Google Workspace has no SCIM for custom apps — use
  **OIDC groups claim** and/or **Google directory sync** ([docs/sso.md](sso.md)). SCIM `POST /Groups` links an existing workspace group when `externalId` or a case-insensitive `displayName` matches a local group (for example one created by a marketplace install). SCIM cannot deactivate the last active instance admin: suspending an instance admin locks the admin rows, rechecks for another active admin, and commits the status change with any membership removal in one transaction, so concurrent deactivations cannot remove them all; suspending anyone else takes no admin-wide lock.
Existing per-workspace providers and tokens keep working; migration 0044 promotes a
  provider only when all enabled workspace configurations match. It disables those
  duplicate workspace rows so they inherit future instance changes. If configurations
  conflict, the instance provider stays off, workspace providers stay enabled, and an
  admin warning explains that no provider was chosen automatically.
- Personal access tokens: hashed, scoped, optionally bound to a workspace,
  revocable.
- **Org groups** (`GET/POST/PATCH/DELETE /api/v1/org/groups`, `PUT .../members`): org-scoped
  directory groups for grant subjects; SCIM, OIDC, and Google workspace groups mirror
  into `org_groups` automatically (migration 0055 backfills existing rows).
- **Org roles** (`GET/POST/PATCH/DELETE /api/v1/org/roles`): org-scoped role catalog (custom roles are org-wide; built-ins per org). Changes are audited (`role.create|update|delete`, `scope: org`); deleting a role that is still assigned returns `409`.
- **Org grants** (`GET/PUT /api/v1/org/grants`): list or replace one subject’s grants at org, workspace, or folder scope (`access_grants`, dual-write to `role_bindings` when `FLUTICS_GRANTS_V2` is not `write`).
- **Org billing** (`GET/PATCH /api/v1/org/billing`, managed cell + `FLUTICS_MANAGED_POLICY=operator`): proxies to control plane `/org/v1/orgs/{slug}/billing` with a short-lived signed assertion (`FLUTICS_CELL_BILLING_ASSERTION_KEY`, `FLUTICS_CP_ORG_ORIGIN`).
- **Marketplace** (`GET /api/v1/org/marketplace/listings`, `GET …/listings/{publisher}/{slug}`, `POST …/install`, org principals with `workspaces:update`): browse the public catalog at `FLUTICS_MARKETPLACE_URL` (default `https://login.flutics.com`), verify Ed25519 signatures against `GET /marketplace/v1/keys`, and publish into a workspace through the normal publish pipeline. Listings may be a single app or a signed **bundle** (`kind: bundle` in the manifest) whose member apps install in manifest order; bundle install returns per-app status. The listings API adds `installed` and `update_available` on app and bundle cards for the caller’s org (`update_count` on bundles when multiple members lag); listing detail includes publisher `bio`, `website_url`, and `support_email` when the catalog provides them. Settings → Organization → Marketplace is a responsive card catalog with filters, install/update affordances, and a detail drawer (publisher links are validated client-side).
- **Marketplace auto-update**: instance default (`GET/PUT /api/v1/admin/marketplace/auto-update`, instance admins), workspace override (`GET/PUT /api/v1/workspaces/{ws}/marketplace/auto-update`, `workspaces:read` / `workspaces:update`), per installed app (`GET/PUT /api/v1/w/{ws}/apps/{slug}/auto-update`, `apps:read` / `apps:update`). Each level is **inherit / on / off** (instance is on/off only); effective resolution is app → workspace → org. A cluster job polls the catalog at `FLUTICS_MARKETPLACE_URL` when `FLUTICS_MARKETPLACE_AUTO_UPDATE_INTERVAL` is greater than zero (default `1h`; `0` disables). Only apps whose current version was published with trigger `marketplace` and have install provenance are candidates; upgrades reuse the installer's current `apps:update` (or `apps:create`) rights and apply the new manifest's requested permissions. Destructive catalog plans are skipped (manual `publish --force` required). Apps installed before this release need one reinstall to be tracked. Controls: Instance → Updates & telemetry, Workspace → General, app catalog detail for marketplace apps.
- **Marketplace upgrade and uninstall**: in Settings → Organization → Marketplace, a listing drawer shows each workspace's installed version next to the latest, with **Upgrade** (re-runs `POST /api/v1/org/marketplace/install`, requires `apps:create` or `apps:update` on that workspace) and **Uninstall** (confirm, then `DELETE /api/v1/w/{ws}/apps/{slug}`, shown when you have `apps:delete` and `workspaces:update` on that workspace). Deleting an app that another live app still imports returns **409 Conflict** (`app is imported by: …`); uninstall the importer(s) or delete the workspace first. The footer install/update control is gated the same way. Cards with an update show an **Upgrade** shortcut. Bundles install as a unit; listing detail adds `bundle_installed` (installed member apps per workspace), with per-member version arrows, **Update bundle** when any member lags the latest listing, and **Uninstall bundle** when the caller has `apps:delete` on that workspace. After install or update, when the manifest declares `groups:`, the drawer links to assign members in that workspace (when you have `groups:update` there).
- **Connections broker events** (`POST /_cell/v1/integrations/events`, cell mode): events the control plane forwards, signed with its key ([cell contract](cell-contract-v1.md) section D). The `github` handler is registered when the cell can call the control plane. The `meta` handler delivers verified entries to every installed app in the org that declares `integrations: [{provider: meta, action}]`, once per `delivery_id` (`flutics.integration_events`, migration `0074`); other providers get `501`.
- **Operator logs** (`GET /_cell/v1/operator/logs`, cell mode + cell admin Bearer token): query persisted access and error logs (not exposed on `/api/v1`).
- **Org sample-stack job** (`POST|GET|PATCH /_cell/v1/orgs/{slug}/sample-stack`, cell mode + cell admin Bearer token): job record for the control-plane sample-stack install (`flutics.org_sample_stack_jobs`, migration `0076`; see [cell contract](cell-contract-v1.md)). The cell stores status and log text only. PATCH may re-report `running` with appended log while the install is in progress.
- **`GET /api/v1/me`**: also returns `cell_mode`, `managed_policy`, and `org_permissions` (union for org API authz in the shell).
- **Access grants (migration 0056):** scoped grant rows for org/workspace/folder RBAC.
  `FLUTICS_GRANTS_V2=off` (default) resolves permissions from `role_bindings` only; `dual-write`
  mirrors binding changes into `access_grants`; `read` / `write` resolve from `access_grants` (use
  after backfill).
- RBAC is workspace-scoped: permissions `apps|workspaces|groups|users × create/read/update/delete`
  plus `apps:execute`. Built-in roles are Owner, Admin, Builder (can delete only
  its own apps), Member and Viewer; custom roles are edited in the permissions
  matrix. Roles bind to users or groups.
- Every route declares its permission in one table (`internal/server/routes.go`),
  enforced by middleware. A test fails if a workspace route has none.
  Admins cannot grant permissions they do not hold. A workspace that has an
  Owner cannot be left without one: removing or demoting the last active Owner
  (direct or via group), suspending them, or concurrent removals that would
  empty the owner set return **409**; removing a member revokes their
  workspace-scoped personal API tokens and OAuth grants for that workspace.
  Shell admin pages (Users,
  Groups, Roles, Data, Events) require the matching update permission; members
  with read access still get minimal `id` and name from directory list APIs.
  Workspace **Groups** lists which installed apps declare each group (`apps` on
  the group when you have `groups:update`). **Add user** accepts `groups` with
  the new member’s group ids (idempotent re-invite).
- **Settings layout:** Settings uses a secondary sidebar grouped **Account**,
  **Workspace**, and **Instance** (permission-driven; deep links
  `settings/{section}/{page}`; legacy `settings/{tab}` redirects). Instance
  admins manage company branding under **Instance → Company & branding**;
  workspace admins set display name, icon, and accent under **Workspace →
  General**. See [Extending Settings](apps.md#extending-settings).
- **Company & workspace branding:** Company name, logo, favicon, and primary
  colors (light + dark) live in `instance_settings` key `branding` and apply to
  sign-in, the shell logo/favicon/title, emails, and the default app theme.
  Workspace JSON keeps optional `icon_*` and `accent_color` for the switcher.
  Public read: `GET /api/v1/public/branding` and workspace branding routes
  (back-compat fields). Uploaded logos/icons are stored under `branding/…` keys
  set only by upload handlers; PATCH/PUT branding ignores client `*_key` fields,
  and public asset routes refuse keys outside that prefix. Workspace updates require `workspaces:update`; instance
  updates require an instance admin (`users.is_instance_admin`, granted at upgrade to oldest-workspace Owners and via `FLUTICS_INSTANCE_ADMINS`; manage under Instance → Administrators).
- Rate limits (GCRA, burst = the limit), shared by all instances: 10/min per
  client IP on `POST /api/v1/auth/*` and 30/min on SSO callbacks (both fail
  closed if the store is down), 1200/min per user on the authenticated API,
  600/min per user on `/mcp`, 600/min per user and app on the iframe runtime, and
  the manifest's `rate_limit` per query or action, user and app (defaults
  120/min and 60/min; these fail open). Exceeding one returns 429. The store is
  Postgres (an unlogged table) by default when `FLUTICS_ENV=production` or
  `FLUTICS_RATE_LIMIT_BACKEND=postgres`, Redis/Valkey when `REDIS_URL` is set,
  or process memory with `FLUTICS_RATE_LIMIT_BACKEND=memory` (single instance
  only, not in production). The client IP is the TCP peer unless the peer is in
  `FLUTICS_TRUSTED_PROXIES`; then the rightmost untrusted `X-Forwarded-For` hop
  is used (see [Scaling out](#scaling-out)). CORS is strict: same-origin plus
  explicit `FLUTICS_CORS_ORIGINS`.

**Folders and cross-workspace sharing.** Apps can be filed into nested
workspace folders (depth 5) from the catalog: New folder, breadcrumbs, drag an
app onto a folder (or use its Move menu) and a Share dialog with a live
access preview. Moving an app never changes who can see it. Folders are
organization, not an ACL in phase 1: every workspace member who can read apps
still sees the whole catalog. Workspace admins opt in to sharing per workspace
(off by default) with the Cross-workspace sharing toggle under Workspace →
General or `GET/PUT /api/v1/workspaces/{ws}/sharing-settings`; shared apps then
appear under **Shared with me**. A share grants **Viewer** access — open the
app and run read-only queries under the app's own RLS — to a
user, org **team** (`flutics.org_groups`), workspace, workspace group or public
link; optional manifest `allow_shared: true` on an action lets share recipients
run that action (403 otherwise). Publish warns when any action opts in. Share
recipients are not workspace members and never get publish,
delete, move or share management. Share rows live in `flutics.shares`
(file-level and folder-level); `GET /api/v1/me/shared` returns a projection with
no home-workspace members, settings or other apps (A5). A non-member with a
share runs with `current_user_kind() = 'shared'`, sees only an exact-path app
surface (catalog, manifest, settings, roles and audit stay 404), and revocation
bumps the workspace epoch so live app tokens and signed file/delivery URLs die
on the next request. Folder deletion refuses non-empty folders; group shares
must name a group of the sharing workspace.

**Data sharing.** Tables are private by default. A table or a versioned
export (`deals_v1`, a view in `exports_app_{id}`) declares a visibility level:

| | who can import | approval |
|---|---|---|
| `private` | only the owning app | – |
| `protected` | apps or workspaces in `share_with`, or with an approved grant | the exporter's owner or a workspace admin |
| `public` | any app in the same workspace | none (other workspaces need a grant) |

Importers get `SELECT` on the export views only, with end-user RLS still on.
`share_with: [app:importer]` admits an app, not a person: unless the exporter's
RLS or the export's SQL checks the user, every user of the importing app can read
the view through its queries. Limit such a query with `require: finance-team` (a
workspace group) or a user check such as `has_group('finance-team')` in its SQL.
Validate and publish warn about queries that have neither and about
`semantic:` metrics over the import that lack `requires:`.
Writes across apps go through exported actions, which run under the exporter's
role and RLS. Grants are stored in `flutics.data_grants`; requests, approvals
and revocations are shown in the catalog, on the app detail page and on the
admin Data page. Workspace **datasets** (`kind: dataset`, admin-owned shared
tables such as FX Rates) are managed on the Data page or with
`POST /api/v1/workspaces/{ws}/datasets` and imported the same way.

**External users and public apps.** Internal members use the catalog as today.
**External** users (`kind: external`) are invited by email (magic link or
password); the invite modal shows a copyable link once, which opens `/accept-invite` to complete sign-in. Workspace admins with `users:read` see outstanding invites under **External users** (`GET …/external-invites`); `users:delete` can revoke a pending invite (`DELETE …/external-invites/{id}`), which drops the invite row and removes the unused invited account when safe so the same email can be invited again. They have no workspace roles or admin panel, and open only apps shared
with them at `/w/<workspace>/x/<app>`. **Public** apps are anonymous at
`/p/<workspace>/<app>` when the manifest sets `access.public: true` and an
admin enables public mode on the app. Per-app audience (`internal` /
`external` with specific users or groups / `public`) is edited on the app
detail page; changes are audited. Manifest `access.external` and
`access.public` must be true before those modes can be enabled. Each table,
query and action may set `allow_external` and `allow_anonymous` (default
deny). App SQL may call `current_user_kind()` (`internal`, `external`, or
`anonymous`) and `flutics_rt.link_token_hash()` for per-link
access. Anonymous traffic uses the runtime without login, is rate-limited by IP,
and cannot use API tokens or MCP. Staged file uploads are **off by default**:
set `uploads.enabled: true` and declare `uploads.slots` (or `file` action
arguments with MIME types, extensions, `max_bytes`, `max_files_per_actor`,
`retention`, and who may upload). Bytes are stored in Postgres
(`flutics.app_upload_chunks`) unless legacy bundle storage keys are present.
Mint a short-lived download URL with `POST …/apps/{slug}/files/{id}/url`; the
signed `GET /api/v1/rt/files/{id}` streams bytes with `nosniff`, CSP
`sandbox`, and `Content-Disposition: attachment` except for safe image, PDF,
audio, and video types (HTML, SVG, XML, and other manifest-allowed types
download as attachments).
Instance admins can read per-app usage at `GET /api/v1/admin/uploads/usage`.
`permissions: [microphone]` grants the iframe microphone capability. See
`docs/external-access.md`.

## Storage

App bundles are stored under `<app id>/<version>/app.js`. New publishes go to the
active backend from `FLUTICS_STORAGE` or Settings → Storage: local filesystem,
any S3-compatible bucket (Amazon S3, Cloudflare R2, MinIO, …; `internal/storage`,
aws-sdk-go-v2), or Postgres (`flutics.blobs` when the backend is `postgres`).
The content origin reads the configured store and falls back to `flutics.blobs`
for bundles published before a move off Postgres. Database storage needs no disk or bucket and every instance
sharing the database serves every bundle, which suits hosts with an ephemeral
filesystem (free container tiers such as Render's) and small installations;
prefer S3 for large volumes of assets.

- **Environment**: `FLUTICS_STORAGE=local|s3|postgres` plus the
  `FLUTICS_STORAGE_PATH` / `FLUTICS_S3_*` variables below. Without static keys the default AWS
  credential chain applies (task role, instance profile, `AWS_*`).
- **Settings > Storage** (instance admins, i.e. users who hold the Owner role
  in a workspace): a saved setting overrides the environment until you choose
  *Use server configuration*. *Test connection* checks the bucket
  (`HeadBucket`, then a write/read/delete probe under `.flutics-probe/`) without
  saving; *Save* runs the same check and refuses a backend that fails it.
- Access key ID and secret access key are write-only. They are stored in
  `flutics.instance_settings.secrets_enc`, sealed with AES-256-GCM under a key
  derived from `FLUTICS_SECRET`, and the API returns only whether they are set
  (plus the last four characters of the key ID). A blank field on save keeps
  the stored value. To rotate `FLUTICS_SECRET`, set `FLUTICS_PREVIOUS_SECRET` to
  the old value, deploy the new secret, run `flutics-server -reseal`, then remove
  the previous key (see [Secret rotation](operations.md#secret-rotation)).
- Switching backends does not copy data. Bundles published earlier stay
  readable: the previous backend is kept as a read fallback while the process
  runs, and at startup the server always falls back to the local
  `$FLUTICS_DATA_DIR/bundles` directory. Bundles left in a different bucket
  after a move need a republish (or a copy under the new prefix).

API: `GET|PUT|DELETE /api/v1/admin/settings/storage`,
`POST /api/v1/admin/settings/storage/test` with
`{"config": {"kind": "s3", "s3": {"bucket", "region", "endpoint", "path_style", "prefix", "access_key_id", "secret_access_key"}}}`
(or `{"config": {"kind": "postgres"}}`). Data retention:
`GET|PUT|DELETE /api/v1/admin/settings/retention` with
`{"config": {"events_days", "webhook_deliveries_days", "audit_days"}}`.

## Cache and realtime

With `REDIS_URL` set, an app can declare `cache:` namespaces. Actions write them
with `caches:`: each row of the select is one `key` and `value` (null deletes),
sent after the action commits. At most 50 entries per action, 16 KiB per value
and 1000 live entries per app (new keys beyond that are dropped). A rolled back
action writes nothing. If Redis is down the action still succeeds and the old
value can stay until its TTL. A full Redis refuses new entries and still takes
deletes. Anonymous and external callers'
actions delete entries but never store them. A namespace is per user unless it sets
`shared: true`. Read with
`POST /api/v1/w/{ws}/apps/{slug}/cache/{namespace}/get` (app tokens of active
internal users only; 600 gets per user and app per minute; `{"value": null}` on a
miss or a Redis outage). `flutics_cache_errors_total` counts failed reads and
writes (`op` = `get`, `set`) and dropped entries (`limit`). Apps read with
`cache.get(namespace, key)` from `@flutics/sdk`.

An action with `queue: true` can be sent to run later, with or without Redis, with
`queue.send(action, args, { dedupeKey })` from `@flutics/sdk` or
`POST /api/v1/w/{ws}/apps/{slug}/queue/{action}` with
`{"args": {…}, "dedupe_key": "…"}`. Both return once it is stored. The queue uses
the app-event outbox and dispatcher (retries, dead letters, pause and retry above;
the event type is `queue:{app id}:{action}`). The action runs as the sender, who
must at send and again at every run be an active internal user with
`apps:execute` or an app share, in the action's `require` group. The route takes
only app tokens. Limits: 60 sends per user and app per minute, the action's
`rate_limit` and the action quota (all at send), 16 KiB of arguments, a 200 byte
`dedupe_key`, no file arguments. A repeated `dedupe_key` of the same user and
action stores nothing while the first event is retained. Data actions apply once
per send; webhooks run at least once. There is no ordering and no result.
Arguments are stored in the database until the event is pruned. Queued actions
cannot be replayed.

An app can declare `realtime:` channels, with or without Redis. An action's
`publishes:` selects write messages in the action's transaction (at most 50 of
8 KiB each, kept for 1 hour), and apps follow them with
`realtime.subscribe(channel, { key, onMessage, onResync, onError })` from
`@flutics/sdk`. Delivery is at least once: dedupe by `id`, and refetch on
`onResync` (first connect, and after messages may have been missed). A
channel's `authorize` select decides who may follow a key; it runs as the
subscriber. `require: <group>` limits a channel to members of a workspace group. The stream is server-sent events on
`POST /api/v1/w/{ws}/apps/{slug}/realtime` (app tokens of active internal users
only), ends with the app token and is reopened by the SDK. Limits: 20 topics per
app page, 10 streams per user, 200 per org and 1000 per instance. A proxy in front must not
buffer the response or cut it off sooner than every 20 s of silence, and should
speak HTTP/2 to browsers, because HTTP/1.1 allows about 6 connections per origin
and each open app holds one.

The server refuses `cache:` without `REDIS_URL`. Plan:
[docs/plans/redis-sse.md](plans/redis-sse.md).

## Scaling out

Any number of `flutics-server` instances can share one Postgres database. All
shared state is in Postgres (or Redis for rate limits); nothing depends on
sticky sessions.

| Concern | How instances coordinate |
|---|---|
| Sessions, tokens, settings, apps | rows in Postgres (sessions and PATs are stored hashed) |
| Rate limits | Postgres unlogged table (default) or Redis/Valkey (`REDIS_URL`); GCRA, one atomic statement per check |
| Events | transactional outbox, claimed with `SKIP LOCKED`; each event is delivered once ([Events](apps.md#events)) |
| Periodic jobs (telemetry, cleanup) | `flutics.jobs`: an instance claims a job with one conditional `UPDATE`, so each run happens once per period cluster-wide |
| Settings (storage backend) | saved in Postgres, then `NOTIFY flutics_settings`; every instance reloads, with a 30 s poll as fallback |
| Migrations, seed | `pg_advisory_lock` (727001 migrate, 727002 bootstrap): instances starting together wait for each other |
| Instance list | heartbeats in `flutics.instances` every 15 s (`GET /api/v1/admin/cluster`, instance admins) |
| Git push webhooks | deduplicated by `X-GitHub-Delivery` |
| App bundles | must be shared storage (S3/R2/MinIO, or `FLUTICS_STORAGE=postgres`) with more than one instance; the server warns at startup otherwise |

**Behind a load balancer.** Set `FLUTICS_TRUSTED_PROXIES` to the load balancer's
addresses (CIDRs, or `private` for RFC 1918 + loopback, which suits an ALB in a
VPC). Without it, every request appears to come from the load balancer and all
users share one sign-in rate limit.

**Health.** `GET /healthz` is liveness (process up, no dependencies).
`GET /readyz` is readiness: `503` while draining, when Postgres is unreachable or
when migrations are pending. A Redis outage does not fail it: the answer stays
`200` with `ready (degraded: redis unavailable)` and `flutics_degraded` is `1`.
Redis calls give up after 200 ms. Point the ALB target group at `/readyz`.

**Observability.** Structured logs (`FLUTICS_LOG_FORMAT`, `FLUTICS_LOG_LEVEL`),
optional Prometheus metrics (`FLUTICS_METRICS=on`) and optional OpenTelemetry
traces (`FLUTICS_OTLP_ENDPOINT`) are documented in
[`docs/hosting/observability/README.md`](hosting/observability/README.md).

**Shutdown.** On SIGTERM the server marks itself not ready, waits
`FLUTICS_DRAIN_DELAY` (so the load balancer stops sending traffic), finishes
in-flight requests within `FLUTICS_SHUTDOWN_TIMEOUT`, then stops background work
and removes its heartbeat. Set the ECS `stopTimeout` above the sum.

**Database.** `DATABASE_URL` (or `FLUTICS_DATABASE_URL`) with
`sslmode=require` or `verify-full` for RDS. `FLUTICS_DB_MAX_CONNS` (default 20)
caps each instance's pool, so plan `instances × max_conns` below the RDS
`max_connections`. `FLUTICS_MAX_CONNS_PER_APP` (default 0 = off) caps how many
app runtime sessions one app may hold at once and `FLUTICS_RESERVED_CONNS`
(default 0 = off) keeps that many connections for platform traffic, so one busy
app can neither take the pool nor starve the API; a request that cannot get a
slot within 2s returns **503** with `Retry-After`. `FLUTICS_DB_IAM_AUTH=true` signs a short-lived RDS IAM token
per new connection (needs TLS, `FLUTICS_DB_REGION` or `AWS_REGION`, and
`rds-db:connect` for the task role); the URL then carries no password.

**ECS, N tasks behind an ALB.**

```
ALB (health check /readyz, deregistration delay 15s)
 └─ ECS service, N Fargate tasks: flutics-server
      env: DATABASE_URL=postgres://flutics@db.xxx.rds.amazonaws.com:5432/flutics?sslmode=verify-full
           FLUTICS_DB_IAM_AUTH=true  AWS_REGION=eu-central-1
           REDIS_URL=rediss://master.flutics.xxx.cache.amazonaws.com:6379   (optional)
           FLUTICS_TRUSTED_PROXIES=private  FLUTICS_DRAIN_DELAY=10s
           FLUTICS_STORAGE=s3  FLUTICS_S3_BUCKET=...  FLUTICS_SECRET=(Secrets Manager)
      stopTimeout: 45
 ├─ RDS for PostgreSQL (Multi-AZ)
 └─ ElastiCache for Valkey (TLS, optional)
```

**Compose.** `docker compose -f docker-compose.yml -f compose.scale.yml up --scale api=3`
runs three instances behind nginx on :8080 (`deploy/nginx-scale.conf`); add
`--profile redis` and `REDIS_URL=redis://redis:6379` for the Redis store.

**Check it locally.** `scripts/multi-instance-demo.sh` starts two instances on a
fresh database plus a local collector and checks: migrations racing, the
sign-in and app rate limits shared, events processed once, a settings change
applied on both, telemetry sent once, MCP across instances and graceful
shutdown. Run it again with `REDIS_URL=redis://127.0.0.1:6379/2`.
