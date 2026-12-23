---
name: flutics-app-builder
description: Author flutics.yaml manifests and React/antd frontends for Flutics apps (tables, RLS, queries, actions, SDK). Use when building or changing app behavior or UI—not CLI publish or cross-app sharing (see flutics-cross-app, flutics-cli-publish).
---

# Flutics app builder

Cross-app exports/imports and events: **flutics-cross-app**. CLI, MCP publish loop, and bundles: **flutics-cli-publish**.

## Layout

```
my-app/
  flutics.yaml    # tables, RLS, queries, actions, optional exports/imports
  src/main.tsx    # default-export a React component
```

No server code. The platform creates schema, runs queries under the signed-in user (RLS), serves the bundle in a sandboxed iframe. Data only via `@flutics/sdk`.

Unknown YAML keys are rejected at parse time (`flutics validate`, publish), with a path like `queries.list_items.limts`. In flow maps (`{ ... }`), quote values that look like numbers or contain `:`.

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

access:                         # optional; for external/public sharing (docs/external-access.md)
  external: true
  public: true
  # link_check: <query id>     # optional: query that must return a row for the capability link

permissions: []
groups: []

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
    allow_external: false
    allow_anonymous: false
    sql: |
      select r.id, r.vendor, r.risk, r.score, r.due, u.name as reviewer
      from reviews r left join flutics_users u on u.id = r.reviewer_id
      where (:risk is null or r.risk = :risk)
      order by r.due nulls last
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
    kind: insert_data
    table: reviews
    args:
      vendor: {}
      risk:   { optional: true }
      due:    { optional: true }
    rate_limit: 30/min

  - id: update_review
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

## Rules

- **Column types:** `text`, `int`, `bigint`, `number`, `numeric(p,s)` (quoted), `boolean`, `date`, `timestamp`, `uuid`, `json`, `enum` (`values`), `user`, `ref` (`table`, optional `on_delete: cascade`).
- **RLS helpers:** `current_user_id()`, `current_user_email()`, `has_group('slug')`. Views: `flutics_users`, `flutics_groups`, `flutics_group_members` (workspace-scoped).
- **Queries:** `:named` params only; declare every arg with `type` or `ref: table.column`. Optional args are NULL — use `(:x is null or col = :x)`. `:user_id` / `:user_email` from session. One read-only statement; no DDL/`set`/other schemas. Publishing typechecks SQL against migrated schema.
- **Destructive changes:** dropping/retyping columns needs `flutics publish --force`. `rename_from` renames in place; pair `migrate` / `post_migrate` (`{schema}` in SQL) and `hooks` (idempotent, reapplied each publish).
- **Webhooks:** hosts must be on the allowlist, enforced when the webhook runs (`FLUTICS_WEBHOOK_ALLOWLIST`, Settings → Allowlists). `request.url`: `{{args.*}}`, `{{user.*}}`, `{{app.slug}}`, `{{secret:name}}` (must be declared under top-level `secrets:`; values live in the vault). `call_webhook` returns `status`, `content_type`, `body` (JSON or text), capped by `FLUTICS_WEBHOOK_MAX_BODY_BYTES`. Signed outbound: `Flutics-Signature`. Inbound: `hook: {secret: name}` on an action → `POST …/hooks/{id}` with HMAC; caller is `current_user_kind() = 'hook'` **with no user**, so write the action as a SECURITY DEFINER SQL function call or give the tables an insert policy for that kind. Hook actions cannot be exported or use `allow_anonymous`/`allow_external`. Declared secrets must exist in vault unless `optional: true`.
- **Transactions:** `sequences:`, `state_machines:` + `transition`, `audit.event`, `after_commit` webhooks/email (same steps as `schedules:`). Email/webhook retries ~7.5h; dedupe on `Flutics-Delivery`. `optional: true` webhook skips when secret unset.
- **Meta DMs:** `integrations: [{provider: meta, action: inbound}]`; `permissions: [integrations:send]`; SDK `connectMeta`, `sendMetaMessage`, etc.

## Agent access

Default **read-only** (queries exposed, actions denied). `agent: all | read | none`; per-item `agent: true|false`. Tool names `<app-slug>__<id>`; colliding query/action id gets `_action` suffix. Descriptions become JSON Schema hints; `flutics validate` warns on missing descriptions. Paged queries need top-level `order by` with unique tiebreaker (`created_at, id`). `agent: {confirm: true}` for destructive runs. `403 not_exposed`: need exposure + workspace agent writes + `agent:write` scope. Imported exported actions: both apps must allow agent access.

```yaml
agent: read

queries:
  - id: my_open_deals
    description: Deals I own that are still open
    sql: "select id, name from deals where stage = 'open' order by name"

actions:
  - id: delete_deal
    kind: delete_data
    table: deals
    agent: false
    args: { id: {} }
```

`delete_data` archives then purges after 30 days.

## Schedules

Top-level `schedules:` (UTC, no user; action runs with `groups` only; missed run skipped; idempotent actions):

```yaml
schedules:
  - { name: crm_reminders, cron: "0 7 * * 1-5", action: send_reminders, groups: [sales], args: { window_days: 3 } }
```

Exactly one of `cron` (5 fields) or `every` (≥ `1m`).

## Cache, realtime, queue

```yaml
cache:
  - { name: rates, ttl: 10m }
  - { name: fx, ttl: 1m, shared: true }
realtime:
  - name: deal
    key: true
    authorize: select 1 from deals where id = :key::uuid
```

- **cache:** frontend `cache.get(ns, key)` (signed-in internal only). Actions `caches:` SQL → rows `key`/`value` (not on `call_webhook`). Limits: 50 entries/action, 16 KiB/value, 1000 keys/app.
- **realtime:** `publishes:` on actions; `realtime.subscribe(channel, { key, onMessage, onResync, onError })`. At-most 50 messages/action, 8 KiB each; `require:` / `authorize` on channels.
- **queue:** `queue: true` on action; `queue.send(id, args, { dedupeKey })` — 16 KiB args, no file args, 60/min/user/app.

## Uploads, imports, Snowflake, links

- **uploads:** required for runtime uploads; slot mime/extension/size limits; signed GET downloads are attachment-only except safe image/pdf/audio/video types.
- **Snowflake:** `connections: [{name, kind: snowflake}]`; query `connection:`, optional `role`/`warehouse`/`database`/`schema`; OAuth per user; one SELECT/WITH; no actions on connection. Handle `snowflake_auth_required`.
- **links / search:**

```yaml
links:
  contact: "/contacts/{id}"
search:
  query: search_all
queries:
  - id: search_all
    sql: select 'contact' as type, id::text as id, name as title, email as subtitle from contacts where name ilike '%' || :q || '%' order by name limit 10
    args: { q: { type: text, required: true, max_length: 100 } }
```

SDK: `openRecord`, `recordHref`, `search`, `openRecord` on results.

## Frontend SDK

Allowed imports: `react`, `react-dom`, `antd`, `@ant-design/icons`, `dayjs`, `@flutics/sdk` only.

```tsx
import { useQuery, useAction, toast, Link, useAppRoute, navigateApp, files } from '@flutics/sdk';

const data = useQuery('list_reviews', { limit: 100 });
const act = useAction('create_review');
await files.save(bytes, { filename: 'report.pdf', contentType: 'application/pdf' });
```

- No direct network (CSP → Flutics API only). No `<a download>`, `window.prompt`/`alert`/`confirm` — use antd `Modal`/`Popconfirm`/`message`.
- `query` / `action` throw `FluticsError`. Shell routing: `useAppRoute`, `Link`, `navigateApp` (`/w/{ws}/apps/{slug}/…`).
- Also: `comments.*`, `tables.import`/`exportCsv`, `ImportButton`/`ExportButton`, `DownloadPdf`, `<Metric>`, `<Chart>`, `cache`, `realtime`, `queue`.

## Design guidelines (condensed)

Start from antd; one layout pattern per screen with its own route. Max width ~1280px data / ~720px forms; 4px spacing grid; `theme.useToken()` for colors (light+dark required). Patterns: dashboard (KPI `Card`s), list/detail (`Table` + `/item/:id`), steps (`Steps` + `/step/:n`), board columns, public landing (hero + one CTA). Loading: `Skeleton`; empty: `Empty` + one action; errors: `Alert` + retry. Navigation via `Link`/`useAppRoute`; touch targets ≥40px. No filler copy; demo uses neutral names and `example.com`. Assets via `import` → data URLs; no external fonts/CDNs. Public apps: `allow_anonymous` + rate limits + tight RLS.

## Common pitfalls

- Unknown YAML keys → hard fail with dotted path.
- Unquoted `toolchain` / numeric-looking flow-map values.
- Destructive schema without `--force`.
- Webhook host not on allowlist; missing vault secret blocks publish (unless `optional: true`).
- Queries without stable `order by` break paging.
- Hook actions need DEFINER SQL or RLS for `hook` kind — no session user.
- iframe: no extra npm packages, no arbitrary fetch, no `<a download>`.