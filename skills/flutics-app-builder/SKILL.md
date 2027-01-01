---
name: flutics-app-builder
description: 'Build and change Flutics apps - flutics.yaml manifests, tables and RLS, SQL queries, actions, cross-app share_with/imports and cursors, React + antd SDK UI, validate and publish. Use for app code or manifest work.'
---

# Flutics app builder

App code is a declarative `flutics.yaml` plus one React bundle in `src/main.tsx`; the platform owns the schema, runs SQL under the signed-in user (RLS), and serves the bundle in a sandboxed iframe. There is no server code; data access goes only through `@flutics/sdk`.

Related skills: MCP operations `flutics-mcp-operator`, testing/review `flutics-testing-and-review`, Dolibarr imports `flutics-dolibarr-migration`.

## Layout and loop

```text
my-app/
  flutics.yaml    # manifest: tables, RLS, queries, actions, imports/exports, ...
  src/main.tsx    # default-export a React component
```

```bash
flutics login [--url URL] [--token TOKEN] [--web] [--password-stdin] [--email EMAIL] [--workspace WS]
flutics workspace use SLUG
flutics init SLUG [--name NAME] [--dir DIR] [--template approvals|dashboard|inbox]
flutics validate [DIR]
flutics build [DIR]                       # writes dist/app.js
flutics dev [DIR]                         # publish, then republish on change
flutics publish [DIR] [--force] [--dry-run] [--workspace WS]
flutics publish --git REPO [--ref REF] [--path SUBDIR]
flutics publish --marketplace [DIR_OR_FILE] [--marketplace-url URL] [--unlisted] [--summary S] [--category C] [--description D] [--screenshot FILE]...
```

Environment: `FLUTICS_URL`, `FLUTICS_TOKEN`, `FLUTICS_WORKSPACE`, `FLUTICS_CONFIG_DIR`, `FLUTICS_PASSWORD` (non-interactive login; `--password-stdin` also works). Config is `~/.config/flutics/config.json` (mode `0600`).

**Marketplace publish** (`publish --marketplace`, not combinable with `--dry-run`, `--force`, `--git`, or `--workspace`; `--unlisted` requires `--marketplace`): set `FLUTICS_MARKETPLACE_TOKEN` to a publisher token (`flmp_…`). `--marketplace-url` defaults to `https://login.flutics.com` (must be `https`, or `http` only for localhost). Up to four `--screenshot` files (png/jpeg, each ≤512 KiB). Directory prefers `flutics.yaml`, else `flutics-bundle.yaml`.

**Bundle listings** (`flutics-bundle.yaml`): `manifest: 1`, `kind: bundle`, `name`, `slug`, `version`, ordered `apps:` (1–20 lines, each `publisher/slug@MAJOR.MINOR.PATCH`, no duplicate slugs), optional `groups:` — submit with `publish --marketplace` (no JS bundle upload).

`flutics validate` parses and validates the manifest without a database (errors and warnings; unknown keys are hard errors with a dotted path such as `queries.list_items.limts`). When the app has `src/main.tsx`, validate also runs a frontend TypeScript check (needs `tsc` on `PATH` or `npx`); fix every reported error before publishing. Run `flutics validate` after each edit round. `flutics publish --dry-run` prints the migration plan; always dry-run before changing existing tables. Publish prints the same frontend findings as warnings and still uploads. Publishing applies additive migrations; dropping or retyping columns, dropping tables, narrowing constraints, or dropping exports needs `--force`. A manifest version already published auto-bumps the patch version; an explicit version older than the newest published fails with `409 version X is older than the published Y`. Publishing typechecks SQL against the migrated schema; hooks may not create deferrable constraint triggers. Publish editors/exporters before importers in the same workspace.

## Manifest example

```yaml
manifest: 1
name: Vendor Reviews
slug: vendor-reviews
version: 0.1.0
description: Security reviews of third-party vendors.
category: IT
color: "#6366f1"
toolchain: "2026.10"            # must be quoted; YAML reads 2026.10 as a number
owners: [group:it]
agent: read                     # default: read (queries only); all | read | none

access:                         # optional external/public sharing
  external: true
  public: true
  # link_check: <query id>      # query must return a row for a capability link (allow_anonymous: true)

permissions: []                 # supported: microphone, integrations:send
groups: []                      # declared org groups, if needed

imports:
  - crm.companies

uploads:
  enabled: true
  retention: 24h
  slots:
    attachment_id:
      mime_types: [application/pdf]
      extensions: [pdf]
      max_bytes: 8388608
      max_files_per_actor: 20
      allow_internal: true

secrets:
  - { name: slack_webhook }
  - { name: slack_signing }

tables:
  reviews:
    columns:
      vendor:      { type: text, required: true, max_length: 120 }
      risk:        { type: enum, values: [low, medium, high], default: medium }
      score:       { type: "numeric(5,2)", min: 0, max: 100 }
      due:         { type: date }
      reviewer_id: { type: user, default: $user_id }
      status:      { type: enum, values: [open, closed], default: open }
      version:     { type: int, default: 1 }
    indexes: [[risk], [reviewer_id, due]]
    rls:
      select: "true"
      insert: "reviewer_id = current_user_id()"
      update: "reviewer_id = current_user_id() or has_group('it')"
      delete: "has_group('it')"

queries:
  - id: list_reviews
    description: List vendor reviews, optionally filtered by risk.
    allow_external: false
    allow_anonymous: false
    sql: |
      select r.id, r.vendor, r.risk, r.score, r.due, u.name as reviewer
      from reviews r left join flutics_users u on u.id = r.reviewer_id
      where (:risk is null or r.risk = :risk)
      order by r.due nulls last, r.id
      limit :limit
    args:
      risk:  { type: enum, ref: reviews.risk, optional: true }
      limit: { type: int, default: 50, min: 1, max: 200 }
    rate_limit: 120/min
    limits:
      timeout: 10s
      max_rows: 500
      max_bytes: 65536

  - id: score_by_month
    aggregate:
      table: reviews
      group_by: [risk]
      bucket: { column: due, by: month, as: month }
      metrics: [{ fn: avg, column: score, as: avg_score }, { fn: count, as: n }]
      filters: [{ column: risk, op: eq, arg: risk }]
      limit: 500
    args:
      risk: { type: enum, ref: reviews.risk, optional: true }
    rate_limit: 120/min

actions:
  - id: create_review
    description: Create a review assigned to the signed-in user.
    kind: insert_data
    table: reviews
    args:
      vendor: {}
      risk:   { optional: true }
      due:    { optional: true }
    rate_limit: 30/min

  - id: update_review
    description: Update a review.
    kind: merge_data
    table: reviews
    args:
      id:    {}
      risk:  { optional: true }
      score: { optional: true }
    rate_limit: 60/min

  - id: issue_review
    kind: transaction
    require: compliance
    description: Close a review atomically with version checking.
    agent: { enabled: true, confirm: true }
    args:
      id: { type: uuid, required: true }
      expected_version: { type: int, required: true }
    rate_limit: 30/min
    assertions:
      - id: still_open
        sql: "select status = 'open' and version = :expected_version from reviews where id = :id for update"
        error: { code: NOT_OPEN, message: "Review is no longer open." }
    mutations:
      - kind: update
        table: reviews
        where: "id = :id"
        set:
          status: closed
          version: { increment: 1 }
    audit:
      event: review.closed
      payload: { review_id: ":id" }

  - id: notify_slack
    kind: call_webhook
    request:
      method: POST
      url: "{{secret:slack_webhook}}"
      body: { text: "{{user.name}} flagged {{args.vendor}}" }
      sign: slack_signing
    args:
      vendor: { type: text, max_length: 120 }
    rate_limit: 10/min
```

Unknown YAML keys are rejected at parse time. In flow maps (`{ ... }`), quote values that look like numbers or contain `:`.

## Manifest rules

- **Columns:** `text`, `int`, `bigint`, `number`, `numeric(p,s)` (quoted), `boolean`, `date`, `timestamp`, `uuid`, `json`, `enum` (`values`), `user`, `ref` (`table`, optional `on_delete: cascade`), `file` (upload). Platform columns (`id`, `created_at`, `created_by`, `updated_at`, `updated_by`, `deleted_at`, `deleted_by`) are automatic; do not declare them. Defaults: `$user_id`, `$user_email`, `$now`, `$today`, or a literal.
- **RLS:** every table needs `rls.select/insert/update/delete` predicates (missing policies hide rows and deny writes). Expressions are single, validated (no semicolons) and may only reference this app's tables, imported views, and `flutics_users`, `flutics_groups`, `flutics_group_members`. Helpers: `current_user_id()`, `current_user_email()`, `current_user_kind()`, `has_group('slug')`, `flutics_rt.link_token_hash()`. Writes distinguish 403 `forbidden` (RLS) from 404 `not_found`.
- **Queries:** single read-only `SELECT` with `:named` args; declare every arg with `type` or `ref: table.column` (arg types/defaults inherit from columns when omitted). Optional args are NULL when omitted: use `(:x is null or col = :x)`. `:user_id` / `:user_email` are session-injected. `require:` limits queries and every action kind to a workspace group slug (imports: exporter's); RLS applies too; imported views run under the exporter's RLS, so gate them with it. No schema-qualified names, no DDL/DML/multi-statement, no `FOR UPDATE` (except transaction assertions), and no denied functions (`pg_*`, `set_config`, sequence functions, `current_setting`, catalog access). Defaults: `rate_limit` `120/min`; `limits` allows `max_rows` 1–10000, `max_bytes` 1–10 MiB, `timeout` up to `30s`.
- **Actions:** `kind` is `insert_data`, `merge_data`, `delete_data`, `call_webhook`, or `transaction`. Args map to table columns; keys default to `[id]` for `merge_data`/`delete_data`. Arg defaults/types inherit from columns. Default `rate_limit` is `60/min`. `delete_data` archives a row, purged after 30 days (on hosted cells only when the operator turned the purge on).
- **Transactions:** `kind: transaction` uses `assertions` (SELECT ... with `error: {code, message}` and optional `for update`, which also needs the caller to pass the table's `update` rule; optional args are NULL when omitted) then ordered `mutations` (`sequence.next`, `insert`, `merge`, `update`, `delete`, `transition`; update/delete support `optional: true`, values may be `$user_id`/`$user_email`, `set` supports `{increment: N}`), optional `audit: {event, payload}` and `after_commit` steps. Top-level `sequences:` take a mask like `FA{yy}{mm}-{0000}` and `state_machines:` for `transition`.
- **Cross-workspace shares:** recipients who are not workspace members run as `current_user_kind() = 'shared'`. Scope table RLS with that (and `current_user_id()`). Actions default to denied; set `allow_shared: true` beside `allow_external` to let share recipients run one action (publish warns). Hook actions cannot set `allow_shared`.
- **Webhooks:** `call_webhook` `request.method` is `GET/POST/PUT/PATCH/DELETE`, URL must be https (http only warns for dev) or `{{secret:name}}`, host must be on the runtime allowlist (Settings → Allowlists / `FLUTICS_WEBHOOK_ALLOWLIST`). Template placeholders: `{{args.*}}`, `{{user.*}}`, `{{app.slug}}`, `{{secret:name}}`; declared top-level `secrets:` must exist in the vault unless `optional: true`. Returns `status`, `content_type`, `body` (capped by `FLUTICS_WEBHOOK_MAX_BODY_BYTES`); signing adds `Flutics-Signature`. Signed inbound hooks: `hook: { secret: name }` on an action, `POST …/hooks/{id}`; caller is `current_user_kind() = 'hook'` with no user, so use a SECURITY DEFINER SQL function or add an RLS insert policy for `hook`. Hook actions cannot be exported or use `allow_anonymous`/`allow_external`.
- **Uploads:** runtime uploads need top-level `uploads.enabled: true` and a slot with `mime_types` + `max_bytes` + at least one of `allow_internal` / `allow_external` / `allow_anonymous`; `max_files_per_actor` defaults to 100, retention defaults to `24h`. Slot keys are field names or `action.field`.
- **Schedules:** top-level `schedules:` `{ name, cron | every (>= 1m), action, groups, args }`, UTC, runs with only declared groups (no user); missed runs are skipped; make actions idempotent.
- **Cache / realtime / queue:** `cache: [{name, ttl, shared?}]` (frontend `cache.get`; actions `caches:`; 50 entries/action, 16 KiB/value, 1000 keys/app); `realtime:` channels with `publishes:` on actions (`realtime.subscribe`; 50 messages/action, 8 KiB each); `queue: true` on an action (`queue.send(id, args, {dedupeKey})`; 16 KiB args, no file args, 60/min/user/app).
- **Reports, links, search:** `aggregate:` queries compile to SELECTs (group_by, day/week/month `bucket`, `metrics` count/sum/avg/min/max, `filters`; imported table requires `columns:`). `links:` maps record type to `"/path/{id}"`; `search: { query: <id> }` query needs a text arg `q` and returns `type, id, title, subtitle?`. SDK: `openRecord`, `recordHref`, `search`.
- **Snowflake:** `connections: [{name, kind: snowflake}]`; query `connection:`, optional `role`/`warehouse`/`database`/`schema`; one read-only SELECT/WITH; actions cannot target a connection; handle `snowflake_auth_required`.
- **Meta:** `integrations: [{provider: meta, action: <hook action>}]`; `permissions: [integrations:send]` for `connectMeta`, `listMetaConnections`, `disconnectMeta`, `sendMetaMessage`.
- **Schema changes:** `rename_from` renames in place; `migrate` / `post_migrate` SQL arrays use `{schema}` placeholder; `hooks` are idempotent SQL reapplied each publish. These need a signed marketplace install, or self-hosted an instance admin's `--allow-raw-sql` (not MCP/git). Destructive changes need `publish --force`.

## Cross-app contracts (`exports`, `imports`, `share_with`)

Tables are private unless `visibility: private|protected|public` (a table with `protected`/`public` is exported read-only under its table name), or declared in `exports:`. Export view names must match `^[a-z][a-z0-9_]*_v[0-9]+$`, declare a stable `columns:` contract, have parameterless read-only `sql:`, and `visibility`; optional `share_with: [app:<slug>, workspace:<slug>]` only applies to `protected`. Action exports use `kind: action`, `name` equal to an action id, no `sql`/`columns`.

```yaml
# exporter: crm
tables:
  companies:
    visibility: protected
    share_with: [app:revenue-report]
    columns: { name: text }
    rls: { select: "true" }
exports:
  - name: deals_v1
    visibility: protected
    share_with: [app:revenue-report, workspace:acme-finance]
    sql: |
      select d.id, d.title, d.stage, d.amount, c.name as company
      from deals d join companies c on c.id = d.company_id
    columns: { id: uuid, title: text, stage: text, amount: number, company: text }
  - name: create_deal
    kind: action
    visibility: protected
    share_with: [app:revenue-report]
```

```yaml
# importer: revenue-report
imports:
  - crm.deals_v1
  - crm.create_deal
```

- Imports are `<app-slug>.<export_id>`. Cannot import self, duplicate an import, or collide with a table/import name. Imported views are read-only (`SELECT`); writes go through exported actions. RLS applies on the exporter view. Cross-app actions audit `action.import_call`.
- `public` lets any app in the same workspace import; other workspaces need a grant. `protected` requires an approved grant to the importing app or workspace; `share_with` auto-approves its targets on exporter publish and removes stale manifest-sourced grants. `private` is never importable.
- Publish contracts: changing an imported view's `columns`/contract fails publish (422 `export ... contract changed; imported by app(s): ...`); publish a new export name (`deals_v2`), move importers, then drop `deals_v1`. Dropping an imported export fails (`cannot drop export ...`). Deleting an imported app fails 409 (`app is imported by: ...`). Importer publish fails if the exporter is missing in the same workspace, the export is missing, or private. Order exporter first, then importer. Keep imports a one-way DAG; cycles are not rejected but block ordered publish/delete.
### Events between apps

Emit on `transaction`/data actions with `emits: [{type: "<app-slug>.<name>.v<N>", required: [...], schema: [...], sql: ...}]` (`schema` uses the same Arg types as actions; emit SQL is checked at publish). Each result row emits one event (`subject`, `correlation_id`, `dedupe_key`, `data`); bad payload aborts the action with 422. Consume with `subscribes: [{on: <type>, action: <exported action>, for_each?, only?, groups?, args?}]` (publish after the emitter; `on` fields must exist on its schema); placeholders `{{event.*}}`, `{{data.*}}`, `{{item.*}}`, `{{uuid:a,b}}`; at-least-once delivery, handler must be idempotent (`DUPLICATE`/`ALREADY_APPLIED` are success). SDK: `events.own()` and `events.deliveries({ status, limit })` for this app's subscriptions/deliveries (no payloads).

## Agent exposure

Default is read-only (`agent: read`): queries exposed, actions denied. Set top-level `agent: all | read | none`, and per query/action `agent: true|false` or `{ enabled: true|false, confirm: true }`. Descriptions become MCP hints (and arg `description`s); `flutics validate` warns on missing descriptions and on exposed queries without a top-level `order by`. Agent-paged queries need a top-level `order by` with a unique tiebreaker (`created_at, id`); unordered queries return one truncated page. Imported actions require both apps to allow agent access. `agent: { enabled: true, confirm: true }` (or workspace "Confirm destructive actions") requires explicit confirmation before a write.

## Frontend SDK

Allowed imports: `react`, `react-dom`, `antd`, `@ant-design/icons`, `dayjs`, `i18next`, `react-i18next`, `@flutics/sdk` only. No direct network access (CSP allows only Flutics API), no extra npm packages, no `<a download>`, no `window.prompt`/`alert`/`confirm` (use antd `Modal`/`Popconfirm`/`message`). Assets imported are inlined; no external fonts/CDNs.

```tsx
import { useQuery, useAction, toast, Link, useAppRoute, navigateApp, files } from '@flutics/sdk';

const data = useQuery('list_reviews', { limit: 100 });
const act = useAction('create_review');
await files.save(bytes, { filename: 'report.pdf', contentType: 'application/pdf' });
```

- `useQuery(id, args?)` / `useAction(id)` call declared queries/actions; failures throw `FluticsError` (`status`, `detail`). Shell routing: `useAppRoute()` returns `{ path, search }` (not `query`); read URL params with `new URLSearchParams(search)`. Pass filters as the query string: `navigateApp('/items', 'status=open')` (second argument is `search`, not part of `path`). `Link` and `shellHref` follow the same rule.
  ```tsx
  import { useAppRoute, navigateApp, Link } from '@flutics/sdk';
  const { path, search } = useAppRoute();
  const tab = new URLSearchParams(search).get('tab') ?? 'all';
  return (
    <>
      <Link to="/items" search="status=open">Open</Link>
      <button type="button" onClick={() => navigateApp('/items', 'status=done')}>Done</button>
    </>
  );
  ```
  Also `comments.*`, `tables.import`/`exportCsv`, `ImportButton`/`ExportButton`, `DownloadPdf`, `<Metric>`, `<Chart>`, `cache`, `realtime`, `queue`.
- **Locale and i18n:** the shell resolves the user's saved language, then browser/OS languages, then English, and passes `'en'` or `'pt-BR'` to the app. Read it with `useLocale()` (or `getLocale()`), format with `formatDate`, `formatNumber`, `formatCurrency` from `@flutics/sdk` (Intl), and translate UI copy with `i18next` + `react-i18next` (`en` source catalog and `pt-BR` catalog with the same keys). Manifest `labels:` can carry localized app display names/descriptions:
  ```yaml
  labels:
    en: { name: Sales, description: Quotes and orders. }
    pt-BR: { name: Vendas, description: Orçamentos e pedidos. }
  ```
- **Design:** read [design.md](./design.md) before writing any screen.

## Publish errors and pitfalls

| Symptom | Fix |
|---|---|
| `queries.list_items.limts: unknown key` | typo/unknown YAML key; dotted path names it |
| `toolchain` parsed as number / flow-map value mangled | quote `toolchain: "2026.10"` and numeric/colon flow values |
| destructive publish blocked | `flutics publish --dry-run`, then `--force` only when intentional |
| publish blocked on secret | declare value in vault (Settings → Secrets) or set `optional: true` |
| `403 webhook host ... is not in the webhook allowlist` | add host in Settings → Allowlists |
| `version X is older than the published Y` | bump semver (or remove explicit version to auto-bump) |
| `no app named` / `export is private` / contract changed / imported by | publish exporter first; use a new `_vN` export; do not delete imported apps/exports |
| exposed agent query paging skips/repeats | add top-level unique `order by` |
