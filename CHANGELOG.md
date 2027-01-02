# Changelog

## Unreleased

## 1.19.0 — 2027-01-02

### Security
- App SQL checks now also cover functions written as fields and resolve WITH names by scope; upgrade recommended.

### Added
- **npm:** `@flutics/sdk` on npm (types only); the Flutics server still provides the runtime SDK via the import map. Optional `npm i -D @flutics/sdk` for editors; `flutics init` continues to write the same types in `src/flutics-env.d.ts`.
- **Ops:** soak mode for the native load test.
- **CLI:** the starter app and the `approvals`, `dashboard` and `inbox` templates are complete apps: search and filters, a detail panel beside the list, a phone layout, and a history in approvals. New apps still open empty; **Load sample data** adds example rows that **Remove** deletes in one step.
- **Telemetry:** a failed report is tried again about an hour later, up to three times, then daily; Settings shows last attempt, next try and a failing state, with at most one log warning per day per installation.

### Fixed
- **Branding:** Legacy stored default green (`#059669`) resolves to the accessible default across the API, documents and emails, and the shell logo and bundled site use the same accent.
- **Docs:** the skills and plans no longer say that nothing runs an action on a timer (`schedules:` does), and the app-builder skill says where the types of `@flutics/sdk` are.

### Changed
- **Docs:** Removed stale pricing and repository-visibility copy from the bundled marketing site and plans, and switched hosted-demo references to `https://flutics.com/demo`.
- **Docs:** Swept stale references: seed and version examples match 1.18.0, self-hosting guides cover SSE realtime, CLI/config docs include current flags, and obsolete review, dispatcher, tenancy, rename and 0.9 upgrade notes are gone.
- **Docs:** Rewrote the README first screen around the Business Suite positioning (ready-made apps on your servers or Flutics Cloud, AI/MCP, Brazilian teams and LGPD controls), kept one-command Compose install, and moved deep reference material into `docs/development.md`, `docs/architecture.md`, `docs/apps.md` and `docs/operations.md`.
- **Apps:** the theme for published apps shows waiting states in amber, done in green and rejected or overdue in red, with text contrast of at least 4.5:1 in light and dark. Charts start at 0, use whole numbers for counts, show dates like "Dec 27", and call `onSelect` when a point or bar is clicked.
- **Server:** sign-ins and password changes now wait up to 10 seconds for each password check instead of 3, so a team that signs in at the same moment gets in instead of a 503.

## 1.18.0 — 2027-01-02

### Changed
- **Server:** only 2 to 4 password hashes or checks run at once, depending on the container memory. Other sign-ins and password changes wait up to 3 seconds, then get 503 `overloaded` with `Retry-After`.

### Fixed
- **Server:** memory no longer grows with every app reload.

### Added
- **CLI:** `flutics validate` type-checks app frontends (`src/main.tsx` and imports) with the TypeScript compiler; `flutics publish` reports the same issues as warnings and still uploads. Stdio MCP `validate_manifest` reports type errors as validation errors (`ok: false`); `publish_app` adds them under `validation.warnings`. Requires `tsc` or `npx` on the machine running the CLI. Hosted HTTP MCP and server `publish_app` (manifest + files) do not type-check the frontend; validate and publish answers add a warning to open the app before sharing. `scaffold` SDK typings now include `events` counters, `metricFormatter`, `MetricView`, and related event row types aligned with `web/toolchain/sdk.js`.
- **Docs:** app-builder skill documents `useAppRoute` / `navigateApp` query strings and running `flutics validate` after edits; MCP operator skill clarifies where the frontend check runs.

## 1.17.2 — 2027-01-01

### Added
- **Ops:** hosted read-only checklist in [`docs/operations/hosted-check.md`](docs/operations/hosted-check.md).
- **Ops:** shared-cell load test can open parallel SSE realtime streams via `loadtest/scripts/realtime-clients.mjs` (`RT_CONNECTIONS`, wired from `run-benchmark.sh`). Native ~60s mixes without Docker: `loadtest/scripts/run-native.sh`.

### Changed
- **Docs:** product positioning in the review response plan leads with internal apps; the Business Suite is secondary.

### Fixed
- **SDK and shell:** `formatDate` with `timeStyle` shows date and time. Before, it threw and broke the screen, for example the password reset link dialog and the Automations panel in the suite apps.
- **Archive purge on hosted cells:** the daily purge now goes through every active organization. Before, it saw no apps in cell mode and removed nothing, although the docs promised removal after 30 days. An organization that fails no longer stops the others. It stays **off** on hosted cells until the operator sets `FLUTICS_CELL_DELETED_PURGE=true`; each daily run logs that it is off. Self-hosted servers behave as before.

## 1.17.1 — 2027-01-01

### Fixed
- **Server:** in a container with a memory cap, the Go memory limit follows the cap (unless you set `GOMEMLIMIT`), and requests get `503 overloaded` with `Retry-After` when memory runs short, instead of the process being killed. Health checks always pass.

### Added
- **Ops:** shared-cell load test harness and capacity notes in [`docs/operations/load-test.md`](docs/operations/load-test.md).

## 1.17.0 — 2027-01-01

### Changed
- **`flutics init`:** default app uses a decision-queue UI (summary metrics, status filter, list with drawer) on an items table with owner, status and due date. The app-builder skill adds [`design.md`](skills/flutics-app-builder/design.md) for screen layout patterns.

### Added
- **`flutics init --template`:** optional finished starters `approvals` (approval queue with server-side self-approval and double-decision guards), `dashboard` (KPIs, trend and category charts, exceptions table), and `inbox` (support threads with assignment and replies). Default `flutics init` is unchanged.
- **`flutics-server -purge-count`:** read-only per-workspace report of archived rows past retention: how many the purge would delete, and how many it keeps because another row references them. In cell mode it covers every active org, which the scheduled purge does not reach yet.
- **Sharing:** validate and publish warn when a `semantic:` metric over an imported export lacks `requires:` and every user of the app could query it.
- **CI:** weekly scheduled `go.yml` run; release builds run `govulncheck`, npm audit and a Trivy image scan before `latest` moves and before the Docker Hub mirror. The weekly run also scans the published image.

### Fixed
- **Archive purge:** an expired row stays while a live or still-retained row references it through other archived rows. Before, purging it could cascade and archive that live row. The purge also locks expired rows before it checks them, so a row or foreign key added while it runs is respected, and a table without `deleted_at` no longer makes it fail. `-purge-count` uses the same rule.
- **Actions:** `require: <group>` is now enforced for every action kind, including insert, update, merge, delete, `call_webhook` and imported actions, and for schedules and event deliveries. It was ignored outside transactions, queues and CSV import. Callers outside the group get `403 missing required group …`. Before upgrading, check that each gated action names the group its users are in, and that a schedule or subscription running one lists that group in its `groups:`. Publish warns when it does not. File uploads for a gated action need the group too.
- **Transactions:** `column: null` in a mutation clears the column. Before, it was sent as the text `null`, so the action failed on a reference, user or number column.
- **Transactions:** an assertion that reads an optional argument the caller left out sees `null`. Before, the action failed with a 400.
- **Actions:** an imported transaction called twice with the same `Idempotency-Key` returns the stored result instead of running again.

### Security
- **App SQL is contained.** Queries, actions, hooks, migrations, exports, imports and the purge now run inside functions owned by the app's role, where Postgres refuses every role change. Before, a trigger, default or policy left by a hook could reset to the server's role. Session settings, cursors and prepared statements that app SQL leaves behind no longer reach the server's SQL or the next request. Installed apps are covered from their first query, which also moves objects the server's role still owned to the app's owner role; `flutics-server -repair` does it for all apps at once.
- Publish refuses deferrable constraint triggers and deferrable exclusion constraints in hooks: they could run app code at commit. Make them `not deferrable`. Deferrable foreign and unique keys still work.
- **Images:** builds install Alpine's current security fixes, including busybox CVE-2026-140044.
- **Config files:** `from_env` refuses every server credential environment variable the platform reads (database URLs, signing keys, storage and bootstrap secrets, Redis, webhook signing, cell admin tokens, `FLUTICS_SECRET_<SIGN>`), not only `DATABASE_URL`, `FLUTICS_SECRET` and `FLUTICS_CELL_MASTER_KEY`. The AWS SDK names (`AWS_SECRET_ACCESS_KEY` and the like), `PGPASSWORD` and the CLI's own `FLUTICS_TOKEN`, `FLUTICS_PASSWORD` and `FLUTICS_MARKETPLACE_TOKEN` are refused too: to store an app's own AWS key, export it under another name. `FLUTICS_OIDC_CLIENT_SECRET` stays allowed for instance identity exports.

## 1.16.0 — 2026-12-31

### Added
- **Sharing:** validate and publish warn when a query lets every user of an app read an export shared with that app.
- **Config files:** `flutics apply` and `flutics infra` read `from_env` variables on the machine that runs the CLI and send the values with the request. This also works on hosted workspaces. The MCP `apply_config` tool never sends variables.

### Changed
- **Publish:** app SQL may call a reviewed list of standard Postgres functions, the `flutics_rt` helpers and functions the app creates in its own `hooks`, `migrate` or `post_migrate` SQL. Other functions are refused at validate and publish. Installed apps keep running unchanged until their next publish.

### Security
- **Publish:** each app gets an owner role (`app_<id>_own`) that owns its tables, sequences and functions. Generated DDL, `hooks`, `migrate` and `post_migrate` SQL run as that role instead of the server's role, so an app's publish SQL reaches only its own schema and the exports it may import. Existing apps move on their next publish, or all at once with `flutics-server -repair`.
- **Config files:** when a file gives a group an existing role, the caller must hold that role's stored permissions, also when the file lists the role by name only.
- **Go dependencies updated:** `x/net`, `x/crypto`, `go-jose`, `grpc`, OpenTelemetry and `pgx` move to versions without known vulnerabilities. The released CLI binaries are built with Go 1.27.5 instead of 1.27.0, which fixes 20 standard-library vulnerabilities (the Docker images already used it). CI now fails on known Go vulnerabilities and on high-severity npm ones.

### Fixed
- **Apps:** deleting an app works when the server role does not inherit app roles (hosted cells), and removes both of the app's roles.
- **Repair:** `flutics-server -repair` covers every organization on a hosted cell.
- **Publish:** two publishes at the same time no longer fail with "tuple concurrently updated"; the affected one is retried.
- **Publish:** the change summary lists real changes only, and the CLI prints "no changes" when there are none. Unchanged column defaults are no longer reported as `set_default`.
- **Hosted cells:** the server creates missing organization encryption keys at startup instead of stopping on row-level security.
- **Config files:** a service token needs `groups:update` only when the file changes a group, not when it mentions one. `DATABASE_URL`, `FLUTICS_SECRET` and `FLUTICS_CELL_MASTER_KEY` are always refused in `from_env`.

## 1.15.1 — 2026-12-31

### Security

- **`from_env` in config files is limited to names the operator allows:** workspace and instance config documents read an environment variable only when its exact name is in the new `FLUTICS_CONFIG_ENV_ALLOWLIST` (default none); any other name is refused before anything is written. Hosted cells refuse `from_env` always, and no longer use `FLUTICS_SECRET_<NAME>` for `request.sign`. **Self-hosted installs that use `from_env` must set the allowlist before upgrading.** An instance export names `FLUTICS_OIDC_CLIENT_SECRET` only when it is allowed.

## 1.15.0 — 2026-12-31

### Security
- **Database role:** the Compose files create `flutics` as a `LOGIN CREATEROLE` role instead of a superuser on new volumes, and the server warns at startup when its role bypasses row-level security. Existing volumes keep working. On new volumes, run manual dumps with `pg_dump -U postgres`.
- **Reporting:** `SECURITY.md` describes how to report a vulnerability.
- **Telemetry collector:** the per-IP rate limit uses the client address added by the trusted proxy, not the first `X-Forwarded-For` entry.

### Changed
- **Dependencies:** `react-router-dom` 7 in the web shell and `i18next` 26 in the shell and the app toolchain (it no longer accepts the old `initImmediate` and `interpolation.format` options); `npm audit` reports no known vulnerabilities.

### Fixed
- **Queries:** `require:` on a manifest query was refused as an unknown key. It is now accepted and enforced wherever a query runs, including an email `to_query`; callers outside the group get 403.
- **Manifest:** `require:` accepts every group slug, including short ones such as `hr`.
- **Queries and RLS expressions:** functions that take SQL text as an argument (`ts_stat`, `ts_rewrite`, `crosstab`, `connectby`, `xpath_table`) are refused at publish.
- **Transactions:** `$user_id` and `$user_email` in insert and update mutations store the signed-in user instead of the literal text.

## 1.14.0 — 2026-12-31

### Security
- **Publish:** table `hooks`, `migrate` and `post_migrate` SQL now requires a marketplace signature on hosted cells or an instance admin with `--allow-raw-sql` / `allow_raw_sql` on self-hosted installs (not git deploy, MCP or dataset publish). Already-installed apps are unchanged; self-hosted publish scripts that rely on those fields must pass the flag.

## 1.13.0 — 2026-12-30

### Added
- **Localization:** shell and web UI are available in English and Brazilian Portuguese; the language follows the saved user preference, then browser/OS language, then English, with a picker in Settings → Profile → Language. Built-in emails (password reset, mentions, test) follow the recipient's locale, with password reset also honoring `Accept-Language`.
- **Apps:** the shell passes the active locale to sandboxed apps (`flutics:init`/`flutics:locale`) and `@flutics/sdk` adds `useLocale()`, `getLocale()`, `formatDate`, `formatNumber`, and `formatCurrency`; the toolchain exposes `i18next` and `react-i18next`. Manifests accept localized display `labels` (`en`, `pt-BR`) next to the English source name and description.

## 1.12.1 — 2026-12-30

### Fixed
- **Sealed secrets:** a legacy (unprefixed) sealed value whose first byte happened to equal the version marker could not be opened (about 1 in 256); grant listings now have a stable order.
- **App events:** subscribers can publish before an emitter exists for that type; the first emitter publish is checked against pending subscribers so incompatible schemas still fail with **422**.
- **CI:** the Go workflow now runs the whole suite against the test Postgres through `scripts/test-db.sh` (it used to set a variable the tests ignore, so database tests skipped) and fails on database skips.
- **Quotas:** user-scope quotas apply only in the workspace they were set in; workspace admins can no longer overwrite instance-set workspace or app limits or exceed them; the workspace quota listing returns only that workspace's rows.
- **Repair:** `flutics-server -repair` no longer fails with `must be owner of view` on apps with export views when the database role does not inherit app roles.
- **API rate limit:** anonymous requests are limited per client IP (trusted-proxy aware) instead of sharing one bucket.

## 1.12.0 — 2026-12-29

### Added
- **Sharing (DS-5):** manifest action flag `allow_shared` (default off); share recipients run as `current_user_kind() = 'shared'` and may call opted-in actions; publish/API/CLI warnings; action audits record `identity_kind: shared` and `share_id`; org **team** share subjects (`flutics.org_groups`); read-only remote MCP on shared workspaces (queries plus `allow_shared` actions); Settings → Org → Teams admin.

## 1.11.1 — 2026-12-29

### Fixed
- **Supply chain:** restore the full 64-character `docker/dockerfile:1` syntax digest (truncated pin broke release image builds).
- **Release smoke:** Playwright smoke expects the home activity heading `What changed` (not stale `Recent activity`).

## 1.11.0 — 2026-12-29

### Added
- **App events:** optional `emits[].schema` (manifest Arg types) with publish-time emit SQL preparation, subscriber schema checks (`flutics.app_event_types`), emit-time payload validation (**422**), workspace `deliveries_per_minute` quota deferral, and app-scoped `GET …/app-events/own` / `own/deliveries` plus SDK `events.own()` / `events.deliveries()`.
- **Home:** KPI strip (apps, shared-with-me count, publishes this week, folders), recent activity in plain language, top-level folder grid, and shared-with-me cards on the business home view.
- **Sharing:** phase-1 cross-workspace shares use the **Viewer** level (read-only queries; actions refused with **403** for REST, shell and MCP). Same-org enforcement on user and workspace subjects; share create/revoke audits the recipient workspace when known (including the user's primary workspace).
- **MCP:** per-token hourly agent budgets apply to every remote MCP tool call (same `agent:token:` limiter and `429`/`Retry-After` as REST agent endpoints); stateless `/mcp` advertises `tools.listChanged: false` because it cannot push list-changed notifications (tool lists still refresh on each `tools/list`; `flutics_apps_changed` NOTIFY keeps the server cache coherent).
- **GDPR (instance admins):** `GET /api/v1/admin/users/{id}/export` streams a zip of profile, memberships, token metadata, audit entries, and manifest-declared app rows with `user`-typed columns; `POST …/anonymize` revokes access, removes memberships, pseudonymizes the user row and audit metadata, and returns app tables that still reference the user id (`user.export` / `user.anonymize` audits).
- **Supply chain:** Dependabot for Go, npm, Docker and GitHub Actions; Docker base images pinned by digest in `Dockerfile`, `Dockerfile.aio`, and `Dockerfile.cloud`.

### Changed
- **Agent skills:** the pack has four Agent Skills — `flutics-app-builder` (manifests, RLS, queries/actions, `share_with` contracts, SDK UI, validate/publish), `flutics-testing-and-review` (Go/web/Playwright tests, security checklist, PR hygiene), `flutics-mcp-operator` (workspace operations, confirmations, audit) and `flutics-dolibarr-migration` (CSV migrations, load order, verification) — with install notes in `skills/README.md` and a Go hygiene test.

### Security
- **Workspaces:** refuse removing, demoting, or suspending the last active Owner of a workspace (row lock + owner count, including group-granted Owner); revoking workspace-bound personal API tokens and OAuth grants on member removal; richer user/group role and remove audit metadata.
- **Public apps:** the direct public query/action endpoints (`POST /api/v1/public/w/{ws}/apps/{slug}/queries/{id}` and `/actions/{id}`) now enforce a manifest `access.link_check` capability link exactly like the app-token mint endpoint, so an anonymous caller must present a valid `link_token` before a link-gated query or action runs.
- **SSO:** OIDC discovery and token exchange now dial through the same private/loopback/link-local address blocklist as outbound webhooks and Snowflake, so a workspace-configured identity-provider issuer cannot reach internal hosts.
- **Queries:** the read-only SQL guard now also rejects the sequence functions (`nextval`, `setval`, `currval`, `lastval`) and catalog introspection (`current_query`, `current_database`, `current_schema`), which mutate state or leak the app's own session SQL.

### Fixed
- **Storage:** app bundles now publish to the configured object store (`local`/`s3`); `postgres` keeps transactional `flutics.blobs` writes, and the content origin serves store objects with a `flutics.blobs` fallback for older publishes.
- **Apps:** refuse `DELETE` of an exported app while another app still imports it (**409**, message lists importer slugs); app delete shares the publish advisory lock, marks pending `event_outbox` rows for that app handled, and audits `app.delete` with the app name; workspace delete audits `workspace.delete` and drops apps that import each other within the workspace.
- **CLI:** refresh OAuth access tokens on 401 for replayable POST/DELETE (and other non-GET) requests; re-read the config file before refreshing to avoid refresh-token reuse when multiple CLI/MCP processes run; atomically rewrite `config.json` with mode `0600`; surface `flutics login` when the refresh grant is invalid.
- **Publish:** per-slug transaction lock and stale `current_version_id` check; reject new explicit manifest versions older than the newest published release; `app.publish` audit includes `from_version`/`to_version`, with `error` outcome rows on failed applies.

### Security
- **Uploads:** signed download URLs (`GET /api/v1/rt/files/{id}`) send `Content-Disposition: attachment` except for safe image, PDF, audio, and video types; responses include `Content-Security-Policy: sandbox; default-src 'none'` and `X-Content-Type-Options: nosniff`.

### Added
- **Workspaces:** `POST /api/v1/workspaces/{ws}/export` streams a zip of manifest-declared app table CSVs for that workspace (`workspaces:update` and `apps:read`, rate-limited); rows are exported as the calling admin under RLS; Settings → Workspace → General includes **Export workspace data** (`workspace.export` audit).
- **Hooks:** signed inbound `POST …/hooks/{id}` calls audit `app.hook_call` per attempt after the workspace and app resolve (app, action, outcome, HTTP status, body size, denial reason — never signature, secret, body, or args).
- **Webhooks:** sync `call_webhook` and `after_commit` outbox deliveries audit `app.webhook_call` per attempt (app, action, method, hostname, outcome, HTTP status, signed flag; optional-secret skips are not deliveries and are not audited).
- **Email:** `after_commit` email enqueue validates rendered subject, body, and reply-to; missing from-address config returns **503**; each action run with email steps audits `app.email_send` (outcome, recipient count, addresses, subject — never bodies).
- **Sharing:** cross-app action imports (`crm.create_deal` on an importing app) write `action.import_call` audit events for successes and denials (undeclared import, missing exporter, grant pending/revoked, execution/RLS failure).
- **Schedules:** app detail lists manifest schedules with enable/disable, last run status and duration, and **Run now** (`GET`/`PATCH`/`POST /api/v1/w/{ws}/apps/{slug}/schedules`); disabled schedules skip the cluster tick; runs audit `schedule.run` / `schedule.enable` / `schedule.disable` (migration `0078`).
- **External users:** workspace admins can list and revoke pending external invites from **Admin → External users** (`GET`/`DELETE …/external-invites`); revoke removes the invite and the unused invited account when safe (`external.invite_revoke` audit).
- **External users:** invite modal shows a one-time copyable link to `/accept-invite`; new accept-invite page (password required) completes signup; removed invite token console logging; signed-out pages (`/accept-invite`, `/reset-password`, `/forgot-password`) no longer bounce to sign-in.
- **Users:** change a member’s workspace group memberships from the user row (non-SCIM groups only).
- **Groups:** workspace group list shows installed apps that declare each group (`apps` when you have `groups:update`); invite/add user with `groups` is covered by API tests.
- **Catalog & groups:** Home and Catalog first-run empty states: admins get a Marketplace button, non-admins are told to ask an admin; group drawer member search by name or email and role placeholder.
- **Marketplace:** bundle grid cards show Installed / update badges (with member count when multiple apps lag); app auto-update setting shows effective value and source (`app`, `workspace`, or `global`).
- **Marketplace:** bundle drawers show **Update bundle** per workspace when member apps lag the latest listing; a post-install groups callout links to assign members; workspace Groups honors `?group=` deep links.
- **Marketplace:** optional manifest `groups:` on apps and bundle listings; install creates missing org groups when the installer has `groups:create`, reuses existing groups by slug, preview endpoint and install-drawer New/Exists tags; groups are kept on uninstall.
- **Marketplace:** per-workspace upgrade and uninstall in the listing drawer, card-level upgrade shortcuts, and mobile toolbar wrap fixes. Install/update actions use each workspace’s `apps:create` / `apps:update`; uninstall uses that workspace’s `apps:delete`. Bundle listing detail includes `bundle_installed` (member apps per workspace) and **Uninstall bundle** in the drawer.

### Fixed
- **Audit:** pagination and CSV/JSONL export no longer skip a row at each page boundary; the workspace audit date filter sends `from` at start of day (matching `to` at end of day).
- Copy buttons on app manifest, OAuth redirect URL and CLI snippets now show an error toast when the clipboard is unavailable.
- **Shell:** copy-to-clipboard buttons report failure when the clipboard is unavailable; New app modal shows the `/mcp` URL for remote MCP clients and labels the CLI stdio proxy separately.
- **Marketplace bundles:** the bundle drawer lists (and "Uninstall bundle" removes) only member apps with marketplace provenance, so a hand-published app sharing a member's slug is never touched.
- **OAuth clients:** register, delete and dynamic-registration toggle report server errors instead of failing silently; delete asks for confirmation. New `settings-account` Playwright spec covers profile, API tokens and OAuth clients at 1280px and 390px.
- **Roles:** org role create/update/delete write `role.create` / `role.update` / `role.delete` audit entries (`scope: org`); deleting a role that is still bound to a user or group, granted, or mapped from an IdP group is refused with `409 Conflict`.
- **Admin shell:** audit detail links and drawer routing, mobile table scrolling and load errors on audit/events/groups, user search and remove confirmation, workspace display-name save guard.
- Marketplace install defaults to the current workspace; catalog empty state links to Marketplace; `testpg-up.sh` matches Postgres binaries to an existing data directory major version.
- **Shell settings & home:** home, catalog, users/roles and settings sub-pages (OAuth, tokens, SSO, org, connections) share loading/error/empty patterns, scrollable tables, and contrast tokens from the marketplace polish pass; SDK tests use `toolchain/sdk.d.ts` instead of `@ts-ignore`.
- **OAuth consent:** secondary and body text on `/oauth/consent` are readable in dark mode (the page renders outside the shell theme wrapper).
- **Shell & marketplace UI:** WCAG AA muted text tokens, focus rings on shell controls, mobile sidebar drawer accessibility, and a card-based Settings → Marketplace with install/update badges and publisher metadata.

### Added
- **Marketplace bundles:** publishers submit `kind: bundle` manifests with `flutics publish --marketplace` (`flutics-bundle.yaml` or a manifest path; no JS upload; optional `--unlisted`). Cells install bundles in manifest order with per-app status (`skipped` when that version is already installed, stop at first failure). Catalog responses carry `kind` and bundle member metadata; Settings → Marketplace shows bundle members and install results.
- **Marketplace auto-update:** instance, workspace and per-app inherit/on/off cascade; a scheduled job polls the catalog every `FLUTICS_MARKETPLACE_AUTO_UPDATE_INTERVAL` (default 1h). Non-destructive catalog upgrades publish under the original installer's current `apps:update` rights; destructive plans are skipped with a log warning. Apps installed before this release need one reinstall to record provenance.

## 1.10.0 — 2026-12-14

### Added
- **Cell marketplace:** org administrators with `workspaces:update` browse the public catalog (`FLUTICS_MARKETPLACE_URL`, default `https://login.flutics.com`), verify bundles against `GET /marketplace/v1/keys`, and install into a workspace via the normal publish path (`GET/POST /api/v1/org/marketplace/…`, Settings → Organization → Marketplace). Free listings only.
- **Org sample-stack job (cell mode):** `POST|GET|PATCH /_cell/v1/orgs/{slug}/sample-stack` stores install progress for the control-plane sample stack (`flutics.org_sample_stack_jobs`, migration `0076`). The cell records status only; it does not seed or publish apps. `skip_inbox` is forced when the org Default workspace has a `meta_webhook` secret or a Meta account binding. POST enqueues under a per-org lock so concurrent requests cannot create two active jobs; stale running jobs fail with a note kept in the log tail. PATCH allows `running`→`running` for log-only runner progress.
- **Forgot password (MDW-107):** the sign-in page links to `/forgot-password`; `POST /api/v1/auth/password-reset/request` emails a single-use link (60 minutes) to an active local user and answers the same for any address. Rate limited per IP and to two requests per address per hour; nothing is sent when no from address is configured.
- **Meta connect routes for apps:** an app that declares `permissions: [integrations:send]` can start a Meta connection, list the workspace's accounts and disconnect one (`POST …/integrations/meta/{connect,connections,disconnect}`, SDK `connectMeta`, `listMetaConnections`, `disconnectMeta`; needs `apps:execute`). The routes need an organization administrator. Accounts that appear after a workspace's connect are bound to it (migration `0075`); sending from or disconnecting another workspace's account is refused. Accounts connected earlier must be disconnected and connected again. No Meta token reaches the app.
- **Meta connections (cell mode):** the cell handles verified `meta` events from the control plane's connections broker and skips repeats of a `delivery_id` per installed app that declares `integrations: [{provider: meta, action}]` (migration `0074`; the action runs as `current_user_kind() = 'hook'` with `{account_id, delivery_id, event}`). Apps that declare `permissions: [integrations:send]` can send a DM through the broker with `POST /api/v1/w/{ws}/apps/{slug}/integrations/meta/messages` or the SDK's `sendMetaMessage`; the EdDSA assertion and Meta token stay in the cell and control plane. Sending needs `apps:execute`; a share is not enough. Requests without the manifest permission are rejected.

## 1.9.1 — 2026-12-12

### Added
- **Installers:** `npm i -g flutics`, `npm i -g flutics-server`, `pip install flutics`, `pip install flutics-server` and `uv tool install flutics` now install the CLI and the server. Releases build both binaries for linux, darwin and windows on amd64/arm64, attach them (and `.sha256`) to the GitHub Release, and publish npm packages with provenance plus per-platform wheels. npm needs `NPM_TOKEN`; PyPI uses trusted publishing and stays off until the `PYPI_PUBLISH` repository variable is `true`; `flutics` and `flutics-server` publish from separate jobs (`pypi` and `pypi-server`) because a trusted publisher maps to one workflow environment per project. The generators live in `packaging/npm` and `packaging/pypi`.
- **License:** Flutics is source-available under the Elastic License 2.0 (ELv2). The full text is in `LICENSE`.

### Fixed
- **Events:** the outbox persister applies the event's own org (`flutics.org_id`) before inserting into `flutics.events`, so `action.executed` events from system, agent and MCP runs persist under forced RLS instead of failing with `42501` on every delivery until dead-lettered. Events now carry `org_id`; older rows resolve it from their workspace. Poison events still dead-letter after the retry schedule.
- **Version:** `flutics-server`, the admin UI and `flutics version` no longer report `0.0.0-dev` on real builds. `-ldflags` still wins; without it the binary reports Go's module version, then the short VCS revision (`-dirty` when uncommitted), and only then `0.0.0-dev`. The core Dockerfile takes `FLUTICS_VERSION` (empty by default) because `.git` is outside the build context.
- **Telemetry:** installs send to the public collector (`https://telemetry.flutics.com/v1/ping`) by default. The Compose file no longer overrides it with `telemetry.flutics.example/v1/telemetry/ping`, a host that does not resolve, and an internal host such as `telemetry:18091` is only reachable inside the receiver's own stack. `FLUTICS_TELEMETRY_URL` still overrides the endpoint; installs that set it to an internal or placeholder host must unset or correct it.

## 1.9.0 — 2026-12-08

### Added
- **Command palette:** typing also searches every app's `search:` query (debounced, `POST /api/v1/w/{ws}/search`); record results show title, subtitle and app · type, and open through the app's `links:`.
- **Cross-app links and search:** a manifest can declare `links:` (record type to route, `"/contacts/{id}"`) and `search: {query}` (a query with a text arg `q`). The SDK gains `openRecord(app, type, id)`, `recordHref(app, type, id)` and `search(q)`; `POST /api/v1/w/{ws}/search` merges every app's results, ranked, as the calling user (RLS applies), and `GET /api/v1/w/{ws}/links` lists the links. The scaffolded `flutics-env.d.ts` now declares `Metric`.
- **Schedules and quotas:** scheduled runs count against the workspace actions-per-minute quota; over quota the run is skipped (`last_status: skipped`) and logged, with no retry.
- **Schedules:** an app manifest can declare `schedules:` (`name`, `cron` or `every`, `action`, `groups`, `args`). The server fires due schedules once across instances as a service identity under the app's role, skips missed runs and records `last_run_at`, `last_status` and `last_error` per schedule (migration `0073`, needs server 1.9+); see `docs/app-events.md`.
- **MCP:** server instructions and the `query_metrics` description steer chatbots to `op=list`, then `query`, then `explain`, to cite metric names, period and lineage warnings, and never to compute money from raw rows. `query_metrics` takes `pricing: {revenue, cost, target_margin}` and adds `margin_pct`, `required_revenue` and `price_change_pct` per row (no elasticity).
- **Semantic layer:** measures and metrics take `format:` (currency with ISO code and minor units, percent, number); `metrics.list` and `query` lineage return it, `<Metric>` renders it and `query_metrics` adds `formatted` rows.
- **Semantic layer:** metric queries and `metrics.explain` over cost rows flag months a cost rule has not allocated, or allocated nothing because the pool or driver had no data (`lineage.warnings`, `lineage.coverage`, `lineage.complete`); `<Metric>` shows them.
- **Semantic layer:** `schedule: hourly|daily` on a cost rule runs it natively (current month, plus the previous one in its first three days) as a system principal; no external cron or API token.
- **Semantic layer:** `metrics.cost_run` writes a `metrics.cost_run` audit event and counts against the workspace action quota.
- **PDF documents:** `PUT/GET /documents` and `POST /documents/{id}/render` on apps, MCP tools `set_document` and `render_document`, and an SDK `<DownloadPdf document record>` button; see `docs/pdf-documents.md`.

### Fixed
- **MCP:** `query_metrics` honors the app's `agent: none` (it returned metrics for apps that hide themselves from agents).
- **Cell:** org deprovision and DEK rotation scope their transaction to the target org, so they work when the server role does not bypass row-level security (before, they returned 500).
- **Scaffold:** the generated `flutics-env.d.ts` declares the full SDK surface (`DownloadPdf`, `ExportButton`, `ImportButton`, `tables`, `files`, `Chart`, `Link`, routing helpers and more).
- **Cell secrets:** after an org DEK rotation, blobs sealed under the retired DEK can still be opened (before, re-sealing failed with "decrypt org secret").
- **Updates:** the admin manual check works while the automatic check is off, and the status endpoint no longer fails before the first check (it scanned a NULL `checked_at`).
- **Apps:** versioned app bundles on the content origin are read from where publish stores them (`flutics.blobs`); with a non-Postgres object store they returned 404.
- **MCP:** `/mcp` accepts public Host headers on a loopback connection (a local reverse proxy); the SDK's localhost check returned 403.
- **Cell publish:** a context that names an org and is also marked system inserts into that org (it used the default org).
- **Config as code:** applying a workspace config that changes an existing custom role fails with 422 before writing anything; custom roles are org-wide (`/api/v1/org/roles`).
- **Performance:** the event log search (`q`) uses trigram indexes on the payload and actor instead of scanning every event (migration `0070`; the build briefly blocks event writes). `pg_trgm` is optional: if the role cannot create it, the migration logs a warning, skips the indexes and the search still works by scanning.
- **MCP:** the in-process loopback buffers at most 32 MiB of a response and fails the call beyond that (was unbounded).
- **Email:** a second send to the same recipient was silently dropped by the default idempotency key; each action run now sends unless the step sets `idempotency_key`.
- **API errors:** agent calls to a query or action that is not agent-exposed return 403 (was 404); "upload already used", an already-used SSO domain and conflicting config-file groups return 409 (were 400/422).
- **Performance:** indexes on the user, folder and exporter foreign keys that permission checks, token and session lookups, app listing and app deletes use (migration `0069`).
- **Security:** the `/metrics` bearer token is compared in constant time.
- **Manifest:** a transaction `insert` or `merge` mutation with `set:` is rejected at publish (use `args:`); before, it published and failed at run time.

### Added
- **Metrics:** an app can declare `semantic:` (models, dimensions, measures; simple, ratio and derived metrics; `status`, `owners`, `requires`) over its tables or imported export views. Metrics compile onto the aggregate engine and are queried through `metrics.list|query|explain`, the `query_metrics` MCP tool and the SDK `<Metric>`, under the caller's RLS. An `aggregate:` query can now read an imported export view (`columns:` checked against the export at publish).
- **Cost allocation:** `semantic.cost_rules` allocate a month's pool metric over a driver metric (largest remainder, exact sums) into `cost_entries`, with a run record and gap notes in `cost_runs`; run with the `metrics.cost_run` action as a finance user.
- **SDK:** `<ImportButton>` and `<ExportButton>` (plus `tables.import` / `tables.exportCsv`) add CSV import with column mapping, dry-run row errors and an update key, and CSV export of a table view, to any app's collection table.
- **CSV export:** `GET …/apps/{slug}/tables/{table}/export.csv` and the `export_csv` MCP tool stream a table or a filtered, sorted view as CSV under the caller's RLS; the file re-imports with `key=id` through an upserting action keyed on `id`.
- **CSV import:** `POST …/apps/{slug}/tables/{table}/import` and the `import_csv` MCP tool load a CSV into a table through its declared insert (or upsert) action, so `require:` groups and argument validation apply to every row (RLS too), with column mapping, `dry_run` row-level errors, batched commits and an optional upsert `key` for idempotent re-imports.
- **Reports:** a query can declare `aggregate:` (group-by, `day|week|month` bucket, `count|sum|avg|min|max` metrics, filters on declared args, row `limit`) instead of `sql`; it is validated at publish, compiled to a read-only SELECT and runs under the caller's RLS with the usual row caps, over the same API, MCP and SDK as any query.
- **SDK:** `<Chart query type="bar|line|number" x y />` draws a declared query's rows as an SVG bar or line chart or a KPI number, following the shell theme and primary color.
- **Email:** a `transaction` action with only an `after_commit` email step (no assertions or mutations) is the platform send-email action; it publishes and runs like any action (same SMTP outbox, quotas, rate limits, RLS).
- **Comments and inbox:** apps can read and add comments on any row (`comments.list/add` in the SDK, `GET/POST /api/v1/w/{ws}/apps/{slug}/records/{table}/{id}/comments`). `@email` mentions notify workspace members; the shell header has a notifications inbox (`GET /api/v1/me/notifications`, `POST …/read`). Comments need app access and a row the caller's RLS shows; a mention never notifies someone who cannot see the row. Migration 0069.
- **Comments:** authors can edit (`PATCH`) and soft-delete (`DELETE`) their own comments; both are audited, and deleting hides the comment's mention notifications. Migration 0070.
- **Comments:** per-user mention notifications setting (Settings → Profile): in the app, in the app and by email, or off. Email goes through the platform email outbox. Migration 0071.
- **Email:** the instance email setting can use `provider: mailgun` (Mailgun-compatible `messages.mime` HTTPS API, key from the vault) instead of SMTP; same outbox, quotas, retries and egress allowlist.
- **Realtime:** at most 200 open streams per org on an instance, so one org cannot use every slot.
- **Realtime:** a channel can declare `require: <group>`; only members of that workspace group can follow it.
- **Cell API:** read-only `GET /_cell/v1/orgs/{slug}/groups`, `/roles` and `/effective-grants` so the control plane can show org permissions.

## 1.8.12 — 2026-12-06

### Fixed
- **Bootstrap:** the first-boot admin is created in the default org, which single-tenant sign-in resolves to. Before, password login failed with "invalid email or password" even though the user existed. `FLUTICS_BOOTSTRAP_ORG` now renames the default org. v1.8.10 and v1.8.11 images cannot start or sign in on a fresh install; use v1.8.12.

## 1.8.11 — 2026-12-06

### Fixed
- **Bootstrap:** the first-boot admin (`FLUTICS_BOOTSTRAP_ADMIN_EMAIL`) failed on a fresh install with a row-level security error. The bootstrap now scopes its transaction to the new org, seeds that org's built-in roles and finds workspaces per org. The v1.8.10 image has this bug; use v1.8.11.

## 1.8.10 — 2026-12-06

Includes `subscribes:` in manifests, app events state, the app queue, realtime and cache, the read-only agent default and the GitHub repository links.

### Changed
- **SDK:** calls fail after 10s without an app token instead of waiting forever.
- **Readiness:** a Redis outage no longer fails `/readyz`. It answers `200` with `ready (degraded: redis unavailable)` and sets the new `flutics_degraded` gauge. Redis calls give up after 200 ms (before: 1 to 2 s). Load balancers keep instances in service; alert on the gauge instead.
- **MCP (agent default):** apps without an `agent` setting give agents read-only access: queries only. `insert_data`, `merge_data`, `delete_data`, `call_webhook` and `transaction` actions need `agent: all` on the app or `agent: true` on the action; imported actions need `agent: all` on the importing app. Builds from `main` since #76 exposed actions by default, so agents lose those tools until the app allows them.
- **Events:** the Postgres outbox now retries a failing delivery over about 7.5 hours (10 s, 1 m, 5 m, 15 m, 1 h, 2 h, 4 h) before dead-lettering (redrive unchanged), where it used to give up after about 30 seconds. `after_commit` webhooks send the event id as `Flutics-Delivery` on every attempt, so receivers can deduplicate retries; it used to change on each attempt.
- **MCP (breaking default):** apps without an `agent` setting now expose their actions to agents, not only queries, including `delete_data`, `call_webhook` and `transaction` actions. Upgrading changes already published apps. Set `agent: read` (queries only) or `agent: false` on an action to keep it hidden. Permissions, token scopes, workspace switches, `require` groups and RLS are unchanged.
- **MCP:** more workspaces can pass the 60 per-app tool cap. The default list then holds the generic tools and pinned apps only; use `?tools=apps` for every tool.

### Fixed
- **Manifest:** `SELECT INTO` is now rejected in manifest SQL, and an empty list item (such as `emits: [null]`) is a parse error instead of a crash.
- **Quotas (security):** a workspace admin could set platform-scope quotas, which cap every workspace in the org, through `PUT /api/v1/workspaces/{ws}/quotas`. That route now accepts only workspace, app and user scopes; platform quotas need an instance administrator (`PUT /api/v1/admin/quotas`). After upgrading, instance administrators should check `GET /api/v1/admin/quotas?scope=platform` and set any unexpected limit to `0` (no limit).
- **Actions:** large integer and decimal arguments keep every digit instead of being rounded through floating point.
- **Webhooks (security):** `{{args.*}}` and `{{user.*}}` values in a webhook `body` are now JSON-escaped, in `call_webhook` and `after_commit` steps. A quote or newline produced an invalid body, and crafted text could add or override fields. A receiver that relied on values being inserted raw now gets them as plain string content. Deliveries already queued keep their old body.
- **Service tokens:** running an app query or action with a service token returns `403` instead of `500`.
- **Sharing:** apps can read the views they import: the importer's runtime role now gets `USAGE` on the exporter's view schema. Upgrading alone does not fix installs: run `flutics-server -repair` once, or republish the exporting or importing app (cells with a non-inheriting migrator: republish).
- **MCP:** `merge_data` tools require only their key arguments, optional enum arguments accept `null`, and a `null` optional file argument is treated as no file (on `merge_data` it clears the stored file reference).
- **MCP:** an action with the same id as a query no longer replaces the query tool; the action tool gets an `_action` suffix.
- **MCP:** `?tools=apps` now lists every per-app tool, and `describe_app` and `search_apps` cover apps past the 60-tool cap.

### Added
- **App events:** `GET /api/v1/w/{ws}/apps/{slug}/app-events` gives an app token of a workspace admin the subscriptions with counters, last run and status, and the admin overview has `last_run_at` and `last_status`. New note: `docs/app-events.md`.
- **App queue:** actions with `queue: true` can be sent over `POST …/apps/{slug}/queue/{action}` and run later through the app-event dispatcher as the sending user, whose access is checked again at every run. Optional `dedupe_key`; queued actions cannot be replayed. Migration `0066`. Apps send with `queue.send(action, args, { dedupeKey })` from `@flutics/sdk`.
- **Cell mode:** `POST /_cell/v1/integrations/events` verifies events forwarded by the control plane's connections broker, and a signed client calls the broker. No provider handler yet.
- **Cell mode, GitHub repository links:** organization administrators connect a GitHub account through the control plane and link a branch to an app; a push publishes it, bundled on the server, without `--force`. Settings → Workspace → GitHub. Migration `0068`. A manifest with table `migrate`, `post_migrate` or `hooks` SQL is refused.
- **App cache:** with `REDIS_URL` set, apps can declare `cache:` namespaces (optionally `shared: true`), write them from actions with `caches:` after commit, and read them over `POST …/cache/{namespace}/get`. Apps read with `cache.get(namespace, key)` from `@flutics/sdk`. With `REDIS_URL` set, an invalid URL now stops startup also when rate limits use Postgres or memory.
- **Manifest:** `cache:`, `realtime:` and action `publishes:` are validated.
- **Realtime:** apps declare `realtime:` channels, publish to them from actions with `publishes:` and follow them with `realtime.subscribe` from `@flutics/sdk`: at least once with replay, over `POST …/apps/{slug}/realtime` (server-sent events). Works with or without Redis. Migration `0067`. Proxies must not buffer the stream.
- **App events:** workspace admins (`workspaces:update`) can list event types,
  subscriptions and dead deliveries, pause and resume subscriptions, retry and
  replay over `/api/v1/workspaces/{ws}/app-events`; finished events are pruned
  with the `events_days` retention. Migration `0065`.
- **App events:** data actions publish business events with `emits:` (written in the action's transaction), and apps `subscribes:` exported actions or webhooks to them, with retries, dead-lettering, per-correlation ordering and Prometheus metrics. Migration `0064`.
- **Signed inbound hooks:** an action can declare `hook: {secret: name}` and is then callable only by `POST /api/v1/public/w/{ws}/apps/{slug}/hooks/{id}` with a valid `Flutics-Signature` over the raw body (any `v1=` entry of the declared secret matches, so rotation works). The body is `{"args": {...}}`; `Idempotency-Key` works on `transaction` hooks. The app need not be public; hook actions cannot be exported, anonymous or external, and the hook identity (`current_user_kind() = 'hook'`, no user) runs nothing else. A bad signature, unknown action or unset secret all return the same 401; failures are limited to 30/min per IP, successes to 1200/min per app.
- **Secrets:** a `secrets:` entry can set `optional: true`, so the app publishes before the secret exists; whatever needs it (an optional webhook, a signed hook) stays dormant until it is set.
- **Webhooks:** `optional: true` on an `after_commit` webhook skips the step while a secret it references is unset, instead of failing and retrying.
- **MCP:** `upload_file` stages a file for an action's file argument (`POST /api/v1/workspaces/{ws}/agent/upload`).
- **Tests:** `TestPublishFluticsAppsChainPG` includes billing (run via `scripts/test-db.sh` with `FLUTICS_APPS_ROOT`; PG16 export coverage in `flutics-apps` `export-sql-pg16` job).
- **Operator logs (cell):** Postgres-backed store for `http.access` and ERROR logs; cell admins query via `GET /_cell/v1/operator/logs` (Bearer cell token). Env `FLUTICS_OPERATOR_LOG_STORE` (default on) and `FLUTICS_OPERATOR_LOG_RETENTION_DAYS` (default 7).

### Fixed
- **Apps (cell):** published apps could not open: the shell pointed every org at one content URL (by default `http://127.0.0.1:8081`) that the content listener rejected. Set `FLUTICS_CONTENT_BASE_DOMAIN` to serve each org's apps from `{org}.{domain}`.
- **Publish:** republish export views with `CREATE OR REPLACE` (skip DDL when unchanged; no bulk drop) so importer hooks do not break; without `force`, export drops or contract changes name the importing apps, and no view is dropped with `CASCADE`.
- **Publish:** log non-API publish failures server-side while still returning the detailed message to authorized publishers (#69 follow-up).
- **Publish:** grant SELECT on approved import export views to the migrator role (`current_user`) so `post_import_hooks` can read them after `reset role`, not only the app runtime role.
- **Publish (cell):** apply import export view grants as the exporter runtime role (view owner) so the cell migrator can grant cross-app SELECT.
- **Publish (cell):** resolve `org_id` from the target workspace when the request context has no tenant org (CLI/PAT publish), and set transaction-local `flutics.org_id`.
- **Publish:** run query typecheck after `post_import_hooks` so hook-created objects are visible at prepare time.
- **Publish:** `post_import_hooks` run with exporter export schemas on `search_path` so hooks can reference imported views unqualified.
- **Publish:** Fresh-publish table hooks run as `post_import_hooks` after import privileges so hooks can use imported export views.
- **Publish:** Fresh app publishes run table hooks after all `create_table` steps so early hooks can reference later tables.
- **Publish (cell):** set transaction-local `flutics.org_id` at publish start so FORCE RLS tables (including `blobs`) accept inserts.
- **Publish:** run query typecheck after `post_import_hooks` so hook-created objects are visible at prepare time.
- **Publish:** Cyclic `ref` columns between two tables defer one FK to `add_foreign_key` after both exist (fixes fresh publish when create order would reference a table not yet created).
- **Publish (cell):** Org-scoped control-plane inserts (including `apps`, `app_versions`, `app_audience`, `app_imports`, `data_grants`, and blob rows) set `org_id` from the request tenant instead of the column default; publish stores bundles inside the same transaction as app rows. Static audit `scripts/audit-org-inserts.sh` guards new inserts.
- **Publish (cell):** Postgres bundle storage sets `org_id` on `flutics.blobs` inserts so FORCE RLS passes under the tenant connection; access logs label matched API routes via `statusWriter` instead of `unmatched` when middleware holds a different `*http.Request` than the mux.
- **CLI:** API errors include server `error.code` plus message in the failure string.

### Changed
- **Docs and deploy references:** Replace remaining personal Docker Hub, Render origin, and hosted demo hostnames with neutral `flutics/flutics`, `github.com/flutics/flutics`, `app.flutics.com`, and `flutics.com/demo` in README, AGENTS, release workflow, Render blueprint, plans HTML, and cell handoff tests.

### Added
- **Org billing (3c):** `GET/PATCH /api/v1/org/billing` on managed cells proxies to the control plane with a short-lived signed org-user assertion; Settings → Organization → Billing shows plan/usage or “no plan yet” (no payment provider).
- **Org grants API (3c):** `GET/PUT /api/v1/org/grants` for org/workspace/folder scoped `access_grants`; shell `GET /api/v1/me` adds `cell_mode`, `managed_policy`, and `org_permissions`; Settings → Organization (Access + Billing stub).
- **Grants resolver (3b):** in-process LRU (60s TTL, `grants_epoch`-keyed) for grants v2 effective; folder ancestor grants in `EffectiveInFolder`; `connection_grants` union in `EffectiveForConnection` when `FLUTICS_GRANTS_V2` is `read` or `write`.

### Fixed
- **CLI publish:** `POST /api/v1/workspaces/{ws}/apps/publish` alias matches the `/api/v1/w/{ws}/apps/publish` handler; nested HTTP middleware no longer wraps `statusWriter` twice (fixes `ResponseController` / multipart publish panics); unknown `/api/` paths no longer surface as HTTP 500 after middleware panic.
- **Add workspace member (cell):** When local membership succeeds but control-plane enrollment fails, the API returns `207` with `added`, `steps`, and `warnings` instead of an error; the shell shows a partial-success message and an enrollment link when available.
- **CLI OAuth login:** `/oauth/authorize` accepts the scopes the CLI requests (`users:create`, `users:read`, `workspaces:read`, plus MCP scopes). Invalid scope redirects include `error_description` and are logged at INFO. CLI loopback callback validates RFC 9207 `iss` when present.
- **Dev seed under RLS:** self-host seed uses the default org (`org.DefaultID`) with demo data and correct `org_id` on writes so `FLUTICS_SEED` works when the app DB role is non-superuser; prior installs with a separate `acme` org (old seed layout) stay untouched; `CreateGroup`, `SetGroupMembers`, and user prefs/layout set `org_id` from workspace/user rows.
- **Grants v2 write:** IdP reconcile, bootstrap Owner bind, directory list/owner checks, and membership drop logic use `access_grants` when `FLUTICS_GRANTS_V2=write`.
- **OAuth CIMD (multi-org cell):** `oauth_clients` primary key is `(org_id, id)` with composite FKs on grants/tokens; org-scoped CIMD cache.
- **CI:** `Go test` workflow runs `go vet` and `go test ./...` on every PR and push to `main`.
- **Cell API:** HTTP tests and contract doc for `GET /_cell/v1/orgs/{slug}/access-grants` (retro PR 41).
- **RBAC:** built-in Admin excludes `billing:manage` (view only) now that Billing is in the catalog.
- **OAuth CIMD (ChatGPT):** accept metadata documents that declare `private_key_jwt` when `token_endpoint_auth_methods_supported` includes `none`; register as a public client with PKCE. Advertise and return RFC 9207 `iss` on authorization redirects. Short negative cache for failed CIMD fetches.
- **OAuth authorize:** unknown-client responses no longer echo CIMD fetch or disabled-client lookup details (avoids client enumeration / egress oracles).
- **Cell OAuth:** authorize rejects unknown clients with a message that distinguishes dynamic registration from HTTPS client metadata document URLs; org-subdomain MCP discovery e2e and cross-org DCR regression tests.
- **Migration 0055:** replace invalid table-level `UNIQUE ... WHERE` with a partial unique index (`org_groups_org_external_id_uq`); fixes boot failure on Postgres 16+.

### Added
- **Org role catalog (migration 0061):** custom roles are org-scoped (`workspace_id` null); legacy workspace rows recorded in `role_workspace_catalog_legacy`; `GET/POST/PATCH/DELETE /api/v1/org/roles`.
- **Managed policy flag (Phase C):** `FLUTICS_MANAGED_POLICY=self` (default) \| `operator` parsed at startup; no UI locks yet.
- **Billing permissions (migration 0060, PR 9/9):** `billing:view` / `billing:manage` in RBAC; Owner has both, Admin has view only (no billing UI until managed policy operator).
- **Grants v2 write cutover (PR 7/9):** `FLUTICS_GRANTS_V2=write` stops writes to `role_bindings` and updates `access_grants` only (still resolves from grants).
- **Connection permissions (PR 6/9):** `connections:view` / `connections:use` / `connections:manage` in RBAC catalog; Admin role receives them; migration `0059_connection_grants` table (unused until grant APIs land).
- **Grants epoch (migration 0057, PR 5/9):** `grants_epoch` on `orgs` and `workspaces`; bumps on workspace role binding changes for future cache invalidation.
- **Access grants backfill (migration 0058, PR 4/9):** idempotent copy from `role_bindings`, mapping directory groups to `org_group` subjects when possible.
- **Grants v2 resolver (PR 3/9):** `FLUTICS_GRANTS_V2=read` (or `write`) resolves `rbac.Effective` / `EffectiveOrg` from `access_grants` instead of `role_bindings`; default `off` unchanged.
- **Access grants (migration 0056, PR 2/9):** `access_grants` table with RLS; `FLUTICS_GRANTS_V2` (`off` default, `dual-write`, `read`, `write`) mirrors `role_bindings` writes when `dual-write` or `write`.
- **CI:** `.github/workflows/migrations.yml` runs embedded migrations on Postgres 16 (empty DB, upgrade from pre-0055, rollback). Local: `scripts/test-migrations-postgres.sh`.
- **Org groups (migration 0055):** `org_groups` and `org_group_members` with RLS; backfill from workspace directory groups and instance IdP groups; SCIM and directory sync mirror into org groups; `GET/POST/PATCH/DELETE /api/v1/org/groups` and `PUT .../members` (org-scoped `groups:*` via union of workspace RBAC until grants v2).
- **Cell org DEKs (migration 0053):** per-org data encryption keys wrapped by `FLUTICS_CELL_MASTER_KEY`; org secrets at rest (vault, IdP client secret, instance settings secrets, directory sync credentials, legacy connection blobs) seal under the org DEK in cell mode. `PUT /_cell/v1/orgs/{slug}` mints a DEK; `POST .../rotate-dek` and `POST /_cell/v1/kek/rewrap` for DEK and KEK rotation.
- **MCP (cell org hosts):** app catalog, publish, and get_app `url`/`public_url` fields use each org’s shell origin (`https://{slug}.{base}`) in cell mode; new `apply_config` tool matches `flutics apply`; MCP loopback forwards the org `Host` so tool calls resolve the tenant.
- **Telemetry & updates:** default `FLUTICS_TELEMETRY_URL` (`https://telemetry.flutics.com/v1/ping`) and `FLUTICS_RELEASE_URL` (`/v1/latest`); update checks read the release feed before falling back to registry tags; telemetry payloads include `edition`.
- **Branding:** shell favicon and logo match [flutics-site](https://github.com/flutics/flutics-site) (`public/brand/logo.svg`).

### Fixed
- **Cell add user:** map control-plane 401/403 to a clear `FLUTICS_CP_ADMIN_TOKEN` configuration hint; re-issue enrollment from the control plane when re-adding an invite user who never completed cloud enrollment.
- **Issue #9 (cell follow-ups):** document intentional public routes (`/cli/authorize`, manifest schema, runtime file delivery) in `routeIntentionallyPublic` instead of ad hoc test exceptions; org RLS tests assert the DB role is not superuser and cannot bypass RLS before tenant queries.
- **Cell PATs:** personal and workspace service token inserts set `org_id` from the request org so RLS accepts tokens on non-default tenants.
- **CSP (shell):** replace `resize-observer-polyfill` with a native `ResizeObserver` shim so antd’s resize observer no longer calls `Function('return this')()` (browser “blocks eval” warnings on org shells and content iframes).
- **Cell OAuth DCR:** dynamic client registration sets `org_id` on oauth clients and token tables so authorize can resolve the client under org RLS (fixes ChatGPT `unknown client` after DCR).
- **Cell OAuth metadata:** `/.well-known/oauth-authorization-server` and MCP protected-resource metadata derive issuer and endpoints from the org request host (`https://{slug}.{base}`), not `FLUTICS_PUBLIC_URL`.
- **Cell add user:** workspace role and group membership inserts set `org_id` for RLS; new org users call the control plane for enrollment links (no local password).
- **Boot:** first start on an empty database no longer fails when `flutics_schema_migrations` is missing; pending migrations are detected without querying the bookkeeping table.
- **Cell handoff:** control-plane org owners become org admins and instance administrators on first sign-in; each org gets a `Default` workspace at provision, handoff, or cell start-up backfill.
- **Default workspace (cell):** boot ensures built-in roles, attaches org admins to slug `default` on restart, and the shell no longer 404-loops when that workspace is absent.

### Added
- **CLI (cell orgs):** `flutics login --url https://{slug}.flutics.com` uses OAuth browser login (PKCE + refresh token) on hosted orgs; `flutics login --token` stores a personal access token; `flutics users invite` and `flutics users list` call workspace user APIs.
- **OAuth CIMD:** authorization-server metadata advertises `client_id_metadata_document_supported`; HTTPS metadata URLs may be used as `client_id` (cached fetch with SSRF controls).
- **Cell host routing:** resolve org from the request `Host` in cell mode, with tenant-aware CORS/CSRF/`shell_url`, `/healthz` on internal hosts, and HTML or JSON not-found/suspended responses per client type.
- Org-scoped identity in cell mode: instance IdP, SSO email domains, SCIM tokens, and IdP group mappings are unique per org; `/orgs/{org}/sso` and `/orgs/{org}/scim/v2` routes resolve the tenant before handlers run.
- `session_directory` and `lookup_session_by_hash` replace the `flutics.session_lookup` RLS escape hatch on `users` and `sessions`.

### Changed
- Cell-mode SSO callback and SCIM base URLs are derived from the request host and path; `FLUTICS_OIDC_*` env fallback applies only when cell mode is off.
- **Central login (cell):** unauthenticated HTML on `{slug}.{base}` redirects to `FLUTICS_CP_ISSUER` with `?org=` and a validated `return=` path; APIs stay `401` JSON. The shell loads `central_login_url` from `GET /api/v1/public/shell-config` and sends clients to the control plane instead of local `/login`. Handoff honors an optional `return` claim on the session JWS.
- **Cell handoff:** `AddMember` sets `workspace_members.org_id` from the workspace row so RLS passes when attaching the first org user to Default.

## 0.9.0 (pre-alpha) — 2026-11-24

### Changed
- **Clean Flutics rename (pre-alpha):** the product, module path, CLI binaries, environment variables, Postgres schemas, metrics, headers, SDK package, and token prefixes use only Flutics names. Pre-launch versioning stays on `v0.x` tags.

## 1.8.9 — 2026-11-16

### Added
- **Instance-wide identity management (MDW-106):** one OpenID Connect provider, one SSO
  email-domain list, one SCIM endpoint and one IdP-group rule list now serve every
  workspace, configured in **Settings → Instance → Single sign-on & SCIM** or in
  `platform.yaml`. Rules map an IdP group to a workspace role and are re-evaluated on
  sign-in, SCIM changes, `meadow apply` and **Re-evaluate now**; only memberships and
  roles a rule created are revoked, so manual grants survive. An instance SCIM token
  provisions the whole directory and deprovisions from every workspace. `platform.yaml`
  gains `identity.oidc`, `identity.sso_email_domains` and `identity.mappings`, with the
  client secret kept write-only through `client_secret.from_env`; plan/diff is
  idempotent and export never contains the value. Migration 0044 makes the identity
  tables nullable per scope, promotes only identical per-workspace provider configs to
  the instance, and leaves conflicting workspace providers enabled with an admin warning
  rather than guessing. Per-workspace SSO/SCIM rows and tokens keep working, and a workspace
  without its own provider falls back to the instance one.

### Changed
- **Instance identity safeguards:** SCIM cannot suspend or deprovision the last active instance administrator, even when several deactivations arrive at once: deactivating an instance admin locks the admin rows, rechecks for another active admin, and commits the status change with the membership removal in one transaction, while suspending anyone else takes no admin-wide lock. Instance-provider JIT cannot grant workspace access without a matching group rule.
- **Plans app agent coordination:** expose only `set_item_status`, `claim_item` and `release_item` to MCP agents; plan notes and other actions remain unexposed.
- **Connections merged into Settings (MDW-102):** the main-navigation Connections page is gone; `/connections` redirects into Settings. Settings → Account → **My connections** now lists every connection available to you with its status, the identity queries run under, and connect/disconnect actions (keypair connections show as no-sign-in-needed). Settings → Workspace → Connections additionally shows auth method, group gate, workspace role allowlist and used-by, and gained a per-connection **Test** (with connect-and-return) plus require-group / role narrowing in the enable form. After an OAuth connect without an explicit return path, users land back on My connections in their workspace.
- **App-row deletion:** an authorized real `DELETE` archives the row for a fixed 30 days before system purge. The purge deletes FK children before parents, and republishing upgrades legacy `FORCE ROW LEVEL SECURITY` tables without granting the app role broader access. The startup upgrade is serialized by a cluster lock, and an app that fails it is logged and retried on the next start instead of blocking startup.

## 1.8.8 — 2026-11-13

### Fixed
- **Instance service tokens can apply infra (the promise from 1.8.5, now true):** `meadow infra apply DIR` failed on `platform.yaml` with `service tokens require a workspace endpoint`. Three independent faults meant the credential 1.8.5 introduced for exactly this never worked: `instance:admin` was not a grantable token scope (creation returned 400, since it is deliberately absent from the workspace permission catalog), the middleware refused every service token on a non-workspace path, and the instance-admin check resolved a user id that a service token does not have. `instance:admin` is now a token-only scope: an unbound service token carrying it may apply instance scope, a workspace-bound token may not hold it, and no workspace role or personal token can obtain it. Same token can then apply each `workspaces/<slug>.yaml`, so one CI credential covers every environment.

## 1.8.7 — 2026-11-13

### Added
- **Per-app pool limits and a reserved slice (PR-16):** app runtime sessions are now bounded per app by `MEADOW_MAX_CONNS_PER_APP`, and `MEADOW_RESERVED_CONNS` keeps that many pool connections for platform traffic, so one noisy app can no longer take the pool or starve the API. A request that cannot get a slot within 2s returns **503** with `Retry-After` (`pool_exhausted`) instead of queueing behind the pool. Both default to `0` (off), so existing deployments behave exactly as before.
- **Config directories (MDW-117):** `meadow infra plan|apply|import` accept a directory instead of a single file. A directory is `platform.yaml` (instance scope: branding, and later email/SSO/integration definitions) plus `workspaces/<slug>.yaml`, one document per tenant; plan and apply walk the tree, report per file, and name each file in the output. `import --dir` writes the same layout, exporting every workspace the token can read and skipping the rest with a warning rather than aborting — which is the normal case for a token scoped to one tenant. Apply plans every document before writing any of them, so one invalid file stops the run with nothing applied; if a later document fails mid-run it says which file failed and how many changes were already written, because earlier documents stay committed. `--instance` and `--workspace` are rejected with a directory, since the layout already carries both scopes.
- **Secret values from environment pointers (MDW-118):** a config document can declare a workspace secret whose value is read from the environment at apply time: `secrets: [{name: snowflake, value: {from_env: SNOWFLAKE_PASSWORD}}]`. The file never carries the value — plain-text `value:` is rejected by the parser, because it would land in git. On apply the server reads the variable, hashes the supplied value and compares it with the stored (decrypted) secret: equal is a noop, different rotates it, and an unset or empty variable is a **warning** that leaves the stored secret untouched, so a CI run without the credential exported still applies everything else. Neither value ever reaches the plan output, a warning, or the audit log. Metadata-only entries patch `kind`/`description`/`apps_may_use` without touching the value or bumping its version.

### Fixed
- **Per-table external access gates reads too (MDW-122):** `allow_external` and `allow_anonymous` were only checked on writes, so an external or anonymous identity passed straight through any table read. That was latent while no route served app table rows — queries are gated per query — but it became a tenant-data leak the moment a generic table-read or data-browser endpoint appeared: an external token would have read every table in the app regardless of its flag. The flags now gate reads as well as writes. Transaction `transition` steps, which read a row and update it in place, were never gated at all and are now included.

### Upgrade notes
- **A `kind: transition` step now enforces the target table's flags.** Previously the only gate was the *action's* `allow_external`/`allow_anonymous`, so an app whose action allowed external users could drive a state machine on a table that did not. That now returns `403`, consistent with [`docs/external-access.md`](docs/external-access.md). A manifest relying on the old gap will start failing after the upgrade.

## 1.8.6 — 2026-11-12

### Fixed
- **CLI browser login:** the authorize page's `Content-Security-Policy` sent `form-action 'self'`, and browsers enforce that directive across the redirect chain of a form submission. The `POST /cli/authorize` succeeded, then the `302` to `http://127.0.0.1:PORT/callback` was blocked, so the code was issued and the CLI never received it — `meadow login` failed with `violates the following Content Security Policy directive: "form-action 'self'"`. The directive now also allows the validated loopback origin. `redirectURI` is already restricted to `http://127.0.0.1:PORT/callback` (loopback IPv4 only, path exactly `/callback`, no query or fragment), so the only origin that can be added is the CLI's own callback.

### Added
- **`meadow apps delete`:** `meadow apps delete SLUG [--yes] [--workspace WS]` deletes an app and drops its schema and data. Previously this was reachable only from the web UI, where the control is hidden unless you hold `apps:delete` **and** are a workspace admin or the app's creator. The app is resolved first, so a wrong slug fails with the server's `404` instead of prompting; without `--yes` the command asks you to retype the slug. Authorization is unchanged: `apps:delete` plus admin or creator.

### Changed
- **Release workflow:** the macOS CLI job is disabled. This repository is private, so `macos-14` runners are not available; the job was being cancelled with zero steps assigned while `continue-on-error: true` made that indistinguishable from success, and every release since v1.8.4 shipped Linux binaries only without saying so. Re-enable the job once the repository is public and hosted macOS runners are available.
- **CI:** one job builds and smoke-tests both images instead of two parallel jobs, and the all-in-one image is built `FROM` the server image so the Go and web stages run once. The release job's `actions/download-artifact` pin is corrected (`fa0a91b8…` → `e00e0059…`, v4.1.8), which is why v1.8.1–v1.8.5 releases needed their assets uploaded by hand.

## 1.8.5 — 2026-11-12

### Added
- **Instance service tokens:** `GET|POST|DELETE /api/v1/admin/service-tokens` (instance admins only) issue machine tokens that are not bound to one workspace, so a single CI credential can plan and apply infra for every environment. `api_tokens.workspace_id` is nullable for `kind='service'` (migration **0042**); an unbound token acts on any workspace with its stored scopes, while a bound token is still refused outside its own.
- **Service tokens in the UI:** **Workspace → Service tokens** and **Instance → Service tokens** create, list and revoke machine tokens and show the value once. The personal-token scope picker now reads `GET /api/v1/permissions` instead of a hardcoded list, which had omitted every write scope (`workspaces:update`, `workspaces:create/delete`, `users:update/delete`, `groups:update/delete`) even though the server accepts them.
- **CLI browser login:** `meadow login` authorizes in the browser by default (or with `--web`) using a two-minute, single-use loopback code bound to a PKCE verifier. CLI tokens are not bound to a workspace; login lists every workspace and auto-selects the only workspace when there is one. `--password-stdin` and `MEADOW_PASSWORD` remain available for CI. Use `meadow workspace use SLUG` to switch workspaces (`meadow use` remains an alias).
- **Workspace service tokens:** `meadow tokens create|list|revoke` and workspace-scoped API routes create opaque, hashed machine tokens with explicit permission scopes. Tokens belong to the workspace, are revocable by workspace admins, and never inherit the creator's permissions; create and revoke are audited. `workspaces:read` plus `workspaces:update` supports config-as-code planning and apply.
- **Config export and `meadow infra` (MDW-115/116):** `GET /api/v1/workspaces/{ws}/config/export` (`workspaces:read`) and `GET /api/v1/admin/config/export` (instance admin) serialize the editable state as a `meadow/v1` document that re-applies as an all-noop. Secrets, tokens and connection credentials are never included. New `meadow infra init|import|plan|apply` commands scaffold a commented config file, import the live state, report drift without failing (`plan` exits 0), and only apply after `--auto-approve` or an interactive confirmation. `--file`/`-f` selects the config file; `--instance` selects the branding scope. SCIM groups export their `source`/`external_id` provenance without member lists. See [`docs/config-as-code.md`](docs/config-as-code.md).
- **Config as code (MDW-30):** `meadow apply [FILE]` reconciles roles, groups, agent/sharing settings and connection enablement from a declarative `meadow.config.yaml`, with `--dry-run`, `--instance` (branding only) and `--workspace`. The API is `POST /api/v1/workspaces/{ws}/config/apply` (session, `workspaces:update`) and `POST /api/v1/admin/config/apply` (instance admin). Applies are idempotent, validate the whole document before writing, never prune omitted roles/groups, and audit as `config.apply`. See [`docs/config-as-code.md`](docs/config-as-code.md).
- **Distributed tracing (PR-18):** OpenTelemetry spans for every HTTP request and every pgx query, exported over OTLP/HTTP. Tracing is off unless `MEADOW_OTLP_ENDPOINT` is set, so self-hosted instances are unaffected. The HTTP server span continues an incoming W3C `traceparent`, so a trace can start at a proxy or load balancer; query spans carry `db.system`, the command tag and a truncated statement (never arguments), plus `meadow.app_id` and `meadow.query_id` when the statement came from a declared query. Access logs gain `trace_id` when a trace is active. Plain HTTP and TLS follow the endpoint URL scheme. See [`docs/hosting/observability/README.md`](docs/hosting/observability/README.md).

### Fixed
- **Infra file selection and SCIM drift:** `infra plan` and `infra apply` accept `--file`/`-f` (which takes precedence over a positional file); imported SCIM groups retain their source and external ID, and plans mark SCIM-protected membership or rename changes as blocked warnings.
- **Secrets:** the manifest parser rejected `secrets:` and `email_templates:` because the strict key check did not know them, so `{{secret:name}}` could never be declared. Both keys now parse as documented.
- **Email secrets:** `{{secret:name}}` in an `after_commit` email is resolved by the send-time worker instead of being sent literally. The value never reaches `meadow.email_outbox` or the delivery log, and an undeclared or missing secret fails that delivery rather than sending the placeholder. Only markers written in the manifest reach that resolver: a marker that appears because a **value** was substituted — including one composed from manifest text plus an argument — is rejected with **400** at enqueue, otherwise whoever controlled that argument could have pulled an app secret into a message sent to an address they chose.
- **Secret in-use check:** deleting a secret that a connection references (key-pair private key or OAuth client secret) now returns **409** listing the connection, instead of breaking that connection at its next query.
- **Sync webhook signing:** `call_webhook` with `request.sign` resolves the signing secret from the app's declared vault secret like `after_commit` webhooks do; `MEADOW_SECRET_<NAME>` remains the fallback for names that are not declared.
- **Agent access:** imported actions now take the same checked path as local ones (registry tools of the importing app), so the per-app admin switch, manifest `agent` flags on both apps, `agent:app:<slug>` scopes, group requirements and confirmation rules can no longer be bypassed by calling `<app>.<action>` directly.
- **Agent paging:** a page trimmed to the byte cap keeps a `next_cursor` at the rows actually returned instead of dropping the continuation (no rows are skipped). Paging is only enabled for queries with a top-level `order by` (one inside a window function, subquery or CTE does not count); unordered queries return one truncated page instead of unstable pages, and ordered queries need a unique tiebreaker such as `order by created_at, id`.
- **Agent tools:** cached `/agent/tools` responses keep the app list (descriptions and owners) on cache hits.
- Stored SQL ending in a `-- comment` no longer swallows the paging wrapper's `) … limit …` clause.

### Changed
- **Smaller images.** The runtime stages carry only what the server needs: the all-in-one image is 32.8 MB compressed (was 46.2 MB) and the two-process image is 21.2 MB (was 32.7 MB). The `meadow` CLI and `git` are no longer bundled. The CLI ships as a static binary attached to each GitHub release (`meadow_<version>_linux_amd64`, `_linux_arm64`, `_darwin_amd64`, `_darwin_arm64`, each with a `.sha256`); download it and run it on your machine, not inside the container.
- **Build:** the web stage of both images builds on the build platform, so cross-building (for example `linux/amd64` on Apple Silicon) no longer crashes esbuild under QEMU. Release images are published for `linux/amd64`; the CLI binaries are built for both `linux/amd64` and `linux/arm64`.
- MCP `run_query`/`run_action` now go through the agent endpoint, so manifest `agent` flags, admin switches and token scopes apply to the generic tools too. `run_query` results include `next_cursor`.
- `publish_app` reports the caller's `can_manage` correctly and trims large dry-run plans.

### Added
- **Agent access (per-app MCP tools):** every app's manifest queries and actions become typed tools named `<app>__<id>` in `meadow mcp` and at `/mcp`, with generated input/output JSON Schemas, descriptions from the manifest, and MCP annotations. New `describe_app` tool; `list_apps` reports exposed query/action counts. Manifest `agent: read|all|none` plus per-item `agent: true|false` and `agent: {confirm: true}`; arg `description` is now parsed and shown to agents. `meadow validate` warns about missing descriptions and unordered exposed queries.
- **Agent REST endpoints:** `GET /api/v1/workspaces/{ws}/agent/tools`, `POST …/agent/call` (paging with signed `next_cursor`, 256 KB result cap, confirmation for destructive actions) and `GET|PUT …/agent/settings`.
- **Agent scopes and budgets:** `agent:read`, `agent:write`, `agent:app:<slug>` on PATs and OAuth grants; per-token hourly tool-call budget (default 600, per workspace). `429` responses carry `Retry-After` and a retry hint.
- **Settings → Workspace → Agent access:** workspace on/off, writes, destructive-action confirmation, hourly budget and per-app overrides. Audit page filters for **Agent calls** and **Client**.
- **Tool modes:** `/mcp?tools=apps|generic|both` and `/mcp?workspace=<slug>`; a PAT bound to one workspace no longer needs the `workspace` argument.
- `meadow_apps_changed` LISTEN/NOTIFY channel invalidates cached agent tool lists on publish, delete and settings changes.
- MCP SDK upgraded to `github.com/modelcontextprotocol/go-sdk` v1.8.0.
- **CI:** `release.yml` publishes the multi-arch all-in-one image to GHCR on a `v*` tag (and on `VERSION` changes), pulls it back and smoke-tests it, then creates the GitHub Release from this changelog.
- **CI:** `pr-image.yml` builds and smoke-tests both images, publishes same-repo PRs at `ghcr.io/<owner>/meadow:pr-<number>` and comments the `docker run` command.
- **CI:** `site.yml` deploys the marketing site to Cloudflare Pages — production on `main`, a preview URL on PRs that touch `site/`.
- **Render:** `previews.generation: automatic` gives every pull request a full copy of the demo environment (services, database, site) that expires after 14 days.
- **Admin-issued password reset:** instance administrators can reset any local user's password from **Users → ⋯ → Reset password**. `POST /api/v1/admin/users/{id}/password-reset` returns a single-use link (`/reset-password?token=…`) that expires after 60 minutes; issuing a new link invalidates the previous one. The target does not need to be a member of the caller's workspace, and workspace administrators cannot issue resets: the password unlocks a global login identity that may hold Owner/Admin authority in another workspace. Redeeming it (`POST /api/v1/auth/password-reset`, previewed with `POST /api/v1/auth/password-reset/verify`) sets the new password and revokes all of the user's sessions, API tokens and OAuth grants. Only the token hash is stored; the raw token is returned once to the admin. SCIM/SSO/Google directory users return 409. Both issuing and redeeming are audit-logged (`user.password_reset`, `user.password_set`).

### Upgrade notes
- Migration **0042** relaxes the API-token owner constraint so `kind='service'` rows may have a null workspace (instance service tokens). Existing rows stay valid.
- Migration **0041** adds workspace ownership and creator metadata to API tokens for service tokens.
- Migration **0038** adds `meadow.password_resets`; it applies on startup and is safe to re-run.

### Upgrade notes
- New migration `0038_agent_access.sql` adds `workspaces.agent_settings`. Defaults keep current behaviour (queries exposed to agents, actions opt-in).
- Tokens without `agent:` scopes keep their existing access through app permissions.

## 1.7.6 — 2026-11-05

### Changed
- **Build:** Go 1.27 (1.24 is out of support). No runtime behavior change.
- **Plans:** the plans are also a Meadow app (`apps/plans`); the roadmap and production-readiness checklists now reflect shipped work (remote MCP OAuth, retention, secret rotation, settings, branding, instance admins, secrets UI, Snowflake connect/test, Playwright).
- **Public site:** `npm run test:site` captures the hero, product section and full page with Playwright.

### Added
- **CI:** a Playwright smoke test for the built image, and a PR image workflow that builds every pull request and runs the browser check.

### Upgrade notes
- No migrations.


## 1.7.5 — 2026-11-03

- Fix: Snowflake SQL API requests now send `Accept: application/json`, so queries and the warehouse list no longer fail with "Unsupported Accept header null".

## 1.7.4 — 2026-11-03

### Added
- **Snowflake: Connect & test (instance Connections):** For user-OAuth connections, **Connect & test** signs the instance admin in to Snowflake (`GET /api/v1/admin/connections/{id}/oauth/start`, instance admin only, no workspace or group membership needed; the callback re-checks admin status), returns to the page and runs the test. **Test** now runs `SELECT CURRENT_USER(), CURRENT_ROLE(), CURRENT_WAREHOUSE()` and shows the result inline (`current_user`, `current_role`, `current_warehouse` in the response). Key-pair connections test directly.
- **Snowflake connection setup:** The OAuth redirect URL is shown with a copy button (also `oauth_redirect_url` on admin connection responses). Workspaces are picked by name. The default warehouse offers the account's warehouses (`GET /api/v1/admin/connections/{id}/warehouses`, `SHOW WAREHOUSES` as the admin).

### Changed
- **Snowflake:** Any member of a workspace that enabled a user-OAuth connection can connect their account; group membership is no longer required.
- **Snowflake:** The account field accepts a pasted account URL (`https://myorg-myacct.snowflakecomputing.com/`); underscores in the account name become hyphens in the hostname.
- **Email test:** A failed test send returns `502` (`email_test_failed`, relay rejected) or `422` (configuration error) instead of `200` with `ok: false`.

### Fixed
- **Snowflake:** Connect (from **My connections** or from an app) downloaded an empty file named `authorize` instead of opening the Snowflake sign-in. The OAuth `state` was sent as raw binary and Snowflake answers a non-UTF-8 state with an empty `400`. The state is now base64url.
- **Snowflake:** If Snowflake rejects the sign-in at the token step, the callback returns `502` `snowflake_oauth_failed` with the reason and the redirect URI to check, instead of an empty `401`.
- **Snowflake:** Editing a connection's availability now saves; in-app Connect returns to the app after sign-in.
- **Email test:** Test emails set the SMTP envelope recipient, so relays no longer reject them with `554 5.5.1 no valid recipients`.

### Upgrade notes
- No migrations. Connect flows started on 1.7.3 and not finished before the upgrade still complete.
- If you created the Snowflake security integration with a different redirect URI, copy the one shown on **Settings → Instance → Connections**.

## 1.7.3 — 2026-10-30

### Added
- **Settings (MDW-100):** Settings uses a secondary sidebar grouped **Account**, **Workspace**, and **Instance** (permission-driven), with deep links `settings/{section}/{page}` and redirects from legacy `settings/{tab}` links. Pages register themselves under `web/src/settings/pages/` (see `web/src/settings/registry.ts`).
- **Company branding (MDW-101):** Company name, logo, favicon, and light/dark primary colors are instance settings (`instance_settings` key `branding`, **Settings → Instance → Company & branding**, color picker). They apply to sign-in, the shell logo/favicon/title, transactional emails (logo header and company footer), and the default app theme. Public read: `GET /api/v1/public/branding`. Workspaces keep only an icon and accent color (**Settings → Workspace → General**). Invalid colors return 400.
- **Instance administrators:** Explicit `users.is_instance_admin` flag. Grant and revoke under **Settings → Instance → Administrators** (`GET|POST /api/v1/admin/instance-admins`, `DELETE /api/v1/admin/instance-admins/{user_id}`; revoking the last instance admin returns 409; grants and revokes are audit-logged). New env var **`MEADOW_INSTANCE_ADMINS`**.
- **Secrets UI (MDW-104d):** Secrets carry a kind and description, instance secrets an optional `apps_may_use`; replace a value or edit details in place. Metadata-only updates use `PATCH` on the existing secret paths. Instance admins can manage any workspace's secrets (`/api/v1/admin/workspaces/{ws_id}/secrets[/{name}]`).

### Changed
- **Instance admin routes** (`/api/v1/admin/*`: instance settings, branding, secrets, connections, audit, quotas, OAuth clients, telemetry, updates) now require `is_instance_admin`. Being Owner of a workspace no longer implies instance admin.
- Workspace branding JSON no longer carries `brand_name`, logo, favicon, or primary color; the public workspace branding route keeps back-compat fields.

### Fixed
- **Secrets:** Replacing a secret value keeps its kind and description; `PATCH` with an empty description clears it; `PATCH` with no metadata fields returns 400.
- **Branding:** Public branding omits logo/favicon URLs when the asset is missing.

### Security
- Branding `PUT`/`PATCH` ignore client-supplied storage `*_key` fields (keys are set only by upload handlers), and public branding asset routes refuse keys outside the `branding/` prefix, including cross-workspace icon reads.

### Upgrade notes
- Migrations **0036** (instance branding) and **0037** (`users.is_instance_admin`) apply on startup; both are safe to re-run.
- **Branding (0036):** Instance branding is created only if none exists. The company name is taken from workspace `brand_name` only when every workspace that sets one uses the same name; otherwise the default applies. Logo, favicon, and primary color come from the **oldest** workspace (by `created_at`). Workspace branding is reduced to `icon_*` and `accent_color` (from the former logo and primary color).
- **Logos uploaded on 1.7.2 and earlier:** On every startup, legacy workspace-scoped logo/favicon objects referenced by instance branding are copied to `branding/instance/*` and the keys are rewritten (idempotent), so existing uploads keep working.
- **Instance admins (0037):** On the first start after upgrade, Owners of the **oldest** workspace (by `created_at`) become instance admins. If no admin can be granted yet, the backfill retries on the next start. Owners of other workspaces lose instance-level access unless granted under **Settings → Instance → Administrators** or listed in **`MEADOW_INSTANCE_ADMINS`** (comma-separated emails of existing users, applied on every start; it never revokes). On fresh installs the bootstrap admin is an instance admin.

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
