# Apps and platform reference

Build apps and use the platform features behind them: config as code, MCP, reports, metrics, events, sharing, webhooks, secrets, email and connections.

## Build an app

**Hosted cell org (e.g. `https://flutics.com/demo`):**

```bash
go build -o flutics ./cmd/flutics
flutics login --url https://flutics.com/demo   # browser OAuth; or flutics login --url … --token flt_pat_…
flutics workspace use default
flutics publish                                    # from the app directory (flutics.yaml + src)
flutics users invite teammate@example.com          # enrollment link printed when the control plane is wired
```

**Local dev:**

```bash
flutics login --url http://localhost:8080
flutics workspace use acme-sales
flutics init vendor-reviews && cd vendor-reviews
flutics dev                    # publish, then republish on every save
flutics publish --dry-run      # show the migration plan
flutics publish --allow-raw-sql   # self-hosted instance admins only: hooks / migrate / post_migrate SQL (also on dev)
flutics publish                # records git sha, branch and origin when run in a repo
flutics publish --git https://github.com/acme/vendor-reviews --ref main --path .
flutics publish --marketplace .            # submit app or bundle to the public marketplace (FLUTICS_MARKETPLACE_TOKEN)
flutics publish --marketplace flutics-bundle.yaml --unlisted   # unlisted bundle listing
flutics apps list
flutics query vendor-reviews list_items --args '{"limit": 5}'
```

On hosted orgs (`central_login_url` in shell config), the CLI opens the org's OAuth
authorize URL, sends you through central login when needed, then stores an access
token and refresh token in `~/.config/flutics/config.json` (mode `0600`). Pass
`--token` with a personal access token from the org UI when browser login is not an option.

On self-hosted instances the CLI opens the browser for login by default when a
browser opener is available; use `flutics login --web` to require browser login.
The browser confirms authorization, then redirects a one-time code to the CLI's loopback listener.
Codes expire after two minutes and are bound to a PKCE verifier. The resulting
token is unbound to a workspace, so it can list all workspaces you belong to;
login prints that list and selects the only workspace automatically when there
is exactly one. Use `flutics workspace use SLUG` to switch the default (`flutics
use SLUG` remains an alias). For CI, `FLUTICS_PASSWORD` and `flutics login
--password-stdin` keep password login available.

The CLI keeps one session in `~/.config/flutics/config.json` (`FLUTICS_CONFIG_DIR` to
use a different file). OAuth sessions auto-refresh on API calls (including publish and
other POSTs) and pick up a newer on-disk refresh token when another CLI process rotated it.
There is no named `profile` command: run `flutics login --url …`
to switch servers, or set `FLUTICS_URL`, `FLUTICS_TOKEN`, and `FLUTICS_WORKSPACE`
for a single shell without writing the config file.

### Config as code

`flutics apply` reconciles roles, groups, workspace settings and connection
enablement from one YAML file (`flutics.config.yaml` by default). Re-running the
same file is a no-op, and `--dry-run` prints the plan without writing. Custom
roles are org-wide: a file can create one, but changing an existing one is refused
(422) and belongs to `/api/v1/org/roles`.

```yaml
apiVersion: flutics/v1
workspace: main
roles:
  - name: Support
    permissions: [apps:read, apps:execute]
groups:
  - name: support
    roles: [Support]
    members: [ana@example.com]
settings:
  agent:
    budget_per_hour: 1200
  sharing_enabled: false
connections:
  - name: warehouse_prod
    alias: wh_prod
    require_group: support
    enabled: true
```

```bash
flutics apply                      # ./flutics.config.yaml
flutics apply --dry-run            # print the plan only
flutics apply --instance           # instance branding and identity (instance admins)
```

Export the current state and manage the file with `flutics infra`:

```bash
flutics infra init                 # commented starter file + .gitignore
flutics infra import               # write the current state to flutics.config.yaml
flutics infra import -o -          # same, to stdout
flutics infra plan                 # print drift as a diff; never fails on drift
flutics infra plan --file infra/main.yaml
flutics infra apply --file infra/main.yaml
flutics infra apply                # plan, confirm, then apply
flutics infra apply --auto-approve # apply without the prompt (CI)
```

`infra import`, `plan` and `apply` accept `--instance` for instance branding and identity and
`--workspace WS` to pick a workspace. Apply refuses to run unattended without
`--auto-approve`. `plan` and `apply` also accept `--file FILE` or `-f FILE`; if
both a positional file and the flag are supplied, the flag takes precedence.
Imports mark SCIM-managed groups with `source: scim` (and `external_id` when
available), and plans show protected SCIM membership/name drift as blocked.
Exports never include credentials or secrets.

Connection credentials and other secrets stay out of the file; definitions live
in **Settings → Instance → Connections**, and workspace enablement lives in
**Settings → Workspace → Connections**. See [`docs/config-as-code.md`](config-as-code.md).

For automation, workspace admins can create service tokens with explicit
workspace permissions. They belong to the workspace, not the admin who created
them, and can be listed or revoked by another workspace admin. The bearer value
is printed only once:

```bash
flutics tokens create --name ci --scope workspaces:read --scope workspaces:update --workspace main
flutics tokens list --workspace main
flutics tokens revoke TOKEN_ID --workspace main
```

| Command | Scopes |
| --- | --- |
| `flutics infra plan`, `flutics infra apply`, `flutics apply` | `workspaces:update` |
| the same, when the file changes an existing group | also `groups:update` and every permission in the roles the group already has |
| the same, when the file adds a group | also `groups:create` (and `groups:update` if it has roles) |
| the same, when the file defines roles or gives a group a role | also every permission in those roles |
| `flutics infra import` | `workspaces:read`, `workspaces:update` and `groups:update` (the file lists member emails) |
| `platform.yaml`, or any of these with `--instance` | `instance:admin` |
| `flutics publish` | `apps:create` for a new app, `apps:update` for an existing one |

A GitHub Actions step, with the URL, the token and any value the file reads with
`from_env` stored as repository secrets:

```yaml
- run: |
    npm install -g flutics
    flutics infra apply --auto-approve
  env:
    FLUTICS_URL: ${{ secrets.FLUTICS_URL }}
    FLUTICS_TOKEN: ${{ secrets.FLUTICS_TOKEN }}
    FLUTICS_WORKSPACE: main
    CRM_API_KEY: ${{ secrets.CRM_API_KEY }}
```

Service-token permissions are exactly the listed scopes; the creator's roles are
never inherited. The matching API is
`GET|POST /api/v1/workspaces/{ws}/service-tokens` and
`DELETE /api/v1/workspaces/{ws}/service-tokens/{id}` (browser session and
`workspaces:update`). A service token has no user, so it cannot run app queries
or actions (`403`); use a personal access token for those.

The manifest format, SDK and sharing rules are in
[`skills/flutics-app-builder/SKILL.md`](../skills/flutics-app-builder/SKILL.md); testing, MCP operations and Dolibarr migrations are in the other [agent skills](../skills/README.md). The JSON Schema is
served at `GET /api/v1/manifest/schema`.

### Building apps

Use the [agent skills](../skills/README.md) to scaffold, wire,
validate and publish apps (CLI or MCP). `flutics validate` checks `flutics.yaml`
and, when `src/main.tsx` exists, runs a frontend TypeScript check in an isolated
temp directory (needs `tsc` on `PATH` or `npx`; missing toolchain prints
`! type check skipped` and does not fail). `flutics publish` prints the same
findings as warnings and still uploads. Stdio MCP `validate_manifest` reports
type errors as validation errors (`ok: false`); `publish_app` warns. `flutics publish --git` clones the repo on the
client and runs the same checks as local publish. Hosted HTTP MCP and server-side
`publish_app` (manifest + files in the request) do not type-check the frontend;
validate and publish answers include a warning to open the app before sharing.
`flutics init` writes a starter manifest
(items with status, priority, owner and due date), a decision-queue style `src/main.tsx`
(summary counts, search and filters, a list with a side panel, and an optional
**Load sample data** button whose rows are marked and removed in one step), and `src/flutics-env.d.ts`
with the types of `@flutics/sdk`. The server provides the SDK at run time; optional
`npm i -D @flutics/sdk` adds the same types for editors (`src/flutics-env.d.ts`
from `flutics init` wins if both are present). Optional `--template approvals|dashboard|inbox` scaffolds a finished example
(approval queue, operations dashboard, or support inbox); see
[`skills/flutics-app-builder/design.md`](../skills/flutics-app-builder/design.md).
Screen layout guidance for agents lives in the same file.
With `FLUTICS_SEED=true`, the dev seed creates the Acme org, workspaces, users
and groups only; publish your own apps into **Acme Sales** to try them in the
shell.

### Localization

The shell supports English (`en`) and Brazilian Portuguese (`pt-BR`). The active locale is the user's saved preference (`PUT /api/v1/me/prefs` with `locale: "en" | "pt-BR" | ""`), otherwise the browser/OS `Accept-Language` / `navigator.languages`, otherwise English. Users pick **System default**, **English**, or **Português (Brasil)** in **Settings → Profile → Language**. Core emails use the recipient's preference (password reset also honors the request's `Accept-Language`).

Manifests may add localized display labels next to the English source `name`/`description`:

```yaml
labels:
  en: { name: Sales, description: Quotes and orders. }
  pt-BR: { name: Vendas, description: Orçamentos e pedidos. }
```

The shell exposes the resolved locale to sandboxed apps in the `flutics:init`/`flutics:locale` bridge messages; `@flutics/sdk` provides `useLocale()`, `getLocale()`, `formatDate`, `formatNumber`, and `formatCurrency` (Intl). Apps can translate with the toolchain's `i18next` and `react-i18next`. Run `npm run test:i18n` in `web/` to check the `en` and `pt-BR` shell catalogs have the same keys.

### CSV import and export

`POST /api/v1/w/{ws}/apps/{slug}/tables/{table}/import` loads a CSV body (up to
64 MB, header row required) into one table. It needs `apps:execute` and goes
through a declared action of that table: `insert_data`, or `merge_data` with
`upsert: true` when `key` is given (`action=<id>` picks one; optional when the
table has exactly one). The action's access rules, `require:` group, rate limit
and argument validation apply to every row, only its arguments can be imported,
and an action with assertions, mutations, emits, publishes, caches, audit,
`after_commit` steps or file arguments is rejected (400), as is a table with no
such action. Rows run as the caller under the app's restricted role, so
row-level security decides each one; only internal users can import. Query
parameters: `mapping={"CSV header":"argument"}` (headers that already name an
argument map automatically; others are ignored and listed as
`unmapped_headers`), `key=<column>` to upsert on `id` or a `unique` column
(re-importing the same file updates instead of duplicating), and `dry_run=true` to validate every row,
RLS and constraints included, in one transaction that is rolled back. Empty cells
become NULL, and required arguments without a default must be mapped. A real run
commits in batches of 500 rows; bad rows are skipped and reported as
`{rows, written, failed, errors:[{row, error}]}` (first 100 errors). MCP:
`import_csv` (same arguments; the app must set `agent: all`).
In an app, `tables.import(table, csv, {mapping, key, action, dryRun})` and
`tables.exportCsv(table, {columns, filter, q, sort, limit})` call these from
`@flutics/sdk`, and `<ImportButton table="deals" action="add_deal" onDone={refetch}/>` /
`<ExportButton table="deals" view={{filter, q, sort}}/>` drop the whole flow into
a collection table: pick a file, map its columns, review the dry run's row
errors, import; export saves the view the table shows.

PDFs: `<DownloadPdf document="quote" record={deal.id}/>` renders a declared HTML
template bound to a query as the signed-in user (RLS applies) and saves it;
`PUT /w/{ws}/apps/{slug}/documents/{id}` and MCP `set_document` declare it.
See `docs/pdf-documents.md`.

`GET /api/v1/w/{ws}/apps/{slug}/tables/{table}/export.csv` streams a table as CSV
(`apps:read`, internal users, RLS decides the rows). It takes the view the
table shows: `columns=a,b` (default `id` plus every column, so the file imports
back with `key=id` through an upserting `merge_data` action keyed on `id`), `f.<column>=<value>` exact filters, `q=` case-insensitive
search over text columns, `sort=<column>` or `-<column>`, and `limit=`. Text cells
starting with `=`, `+`, `-` or `@` are prefixed with `'` so spreadsheets do not
run them as formulas. MCP: `export_csv` (up to 10 000 rows; refused when the
app sets `agent: none`).

The SDK ships `<Chart query="sales_by_month" type="bar" x="month" y="revenue" />` (`type`: `bar`, `line` or `number`): it runs a declared query and draws inline SVG that follows the shell theme; `number` shows the first row's `y` as a KPI.

### MCP

Builder tools: `get_manifest_schema`, `scaffold_app`, `validate_manifest`,
`publish_app`, `apply_config`, `list_workspaces`, `list_apps` (compact: `folder_path`, `shared_from`, effective `level`), `search_apps`,
`run_query`, `run_action`, `import_csv`, `export_csv`, `upload_file` (official Go SDK v1.8).

**Per-app tools.** Every app's manifest queries and actions also become typed
tools named `<app-slug>__<query-or-action>` (for example
`sales-crm__my_open_deals`). Names over 64 characters are shortened with a
stable hash; the full name stays in the tool title. When an action has the same
id as a query, the query keeps the name and the action tool gets an `_action`
suffix. `describe_app` returns one
app's exposed queries and actions with generated input/output schemas,
annotations (`readOnlyHint`, `destructiveHint`, `idempotentHint`,
`openWorldHint`) and descriptions, without SQL or RLS text. `list_apps` reports
how many queries and actions each app exposes.

Exposure is the intersection of the user's permissions (`apps:read`,
`apps:execute`), the token's scopes, the manifest `agent` flags and the
workspace admin switches. By default (no `agent` setting, or `agent: read`)
agents get read-only access: queries are exposed and every action is denied.
`agent: all` also exposes actions, `agent: none` hides the app; per-item
`agent: true|false` overrides, so `agent: true` allows a single action. A call runs with the caller's permissions and row
level security, like the same action in the shell. Agents also see only the
items whose `require` group they belong to. Users who reach an app only through a share get read-only MCP on that workspace
(list/describe/query and per-app tools for exposed queries; actions only when
the manifest sets `allow_shared: true`). Catalog and management MCP tools stay
unavailable. Every action tool
except `insert_data` carries `destructiveHint`. For a file argument, call
`upload_file` (base64 content) and pass the returned id. `agent: {confirm: true}`
(or **Confirm destructive actions** in settings) makes the server ask the MCP
client to confirm before a write; clients without elicitation should ask the
user in chat and call `run_action` again with `confirm=true` (bulk inserts:
`import_csv`; many deletes: `run_query` for ids, then one delete action per id).
Agent `403 not_exposed` means the app needs `agent: all` (or the item `agent:
true`), workspace agent writes enabled, and an `agent:write` token scope. Add
`description` to queries, actions and their args: they
become the tool and argument descriptions, sanitized (markup and control
characters removed, 500/300 characters max). `flutics validate` warns when an
agent-exposed item has no description or an exposed query has no `order by`.

Imported actions (`imports: [crm.create_deal]`) are tools of the importing app
(named `<app>__crm__create_deal`, id `crm.create_deal`) and take the same path
as local actions: the importing app must set `agent: all`, the exporter must expose the action, and the
workspace switches, `agent:app:<slug>` scopes (both apps), group requirements
and confirmation rules apply before anything runs. Imports still need an
approved grant; the runtime enforces that separately. Each attempt writes an
`action.import_call` audit row (caller workspace, actor, source and target app,
export name; denials include the HTTP status).

Agent query paging is only enabled for queries with a top-level `order by`:
LIMIT/OFFSET alone cannot promise stable pages, so an unordered query comes back
as one bounded page with `truncated: true` and no cursor. An `order by` inside a
window function, subquery or CTE does not count, because it does not order the
rows the query returns. The ordering must be unique — add a tiebreaker such as
`order by created_at, id` — since ties on a non-unique key are not stable across
pages. When a page is trimmed to fit the byte budget, the response keeps a
signed `next_cursor` for the rows actually returned, so a client can always walk
to the end without skipping rows.

Connections choose a tool mode with `?tools=apps`, `generic` or `both`
(default: both while the workspace exposes at most 60 per-app tools, otherwise
generic tools plus the user's pinned apps). A PAT bound to one workspace makes
the `workspace` argument optional, and `/mcp?workspace=<slug>` binds the
connection.

**Agent scopes and budgets.** Tokens can carry `agent:read`, `agent:write` and
`agent:app:<slug>` in addition to the usual permissions. A token with any
`agent:` scope only lists and calls tools those scopes allow; tokens created
before these scopes keep working through their app permissions. Each token gets
an hourly tool-call budget (default 600, configurable per workspace under
**Settings → Workspace → Agent access**); over-budget calls return `429` with
`Retry-After` and a retry hint in the tool error. Agent calls are audited as
`agent.call`/`mcp.tool` with token, OAuth client and MCP client name; the Audit
page filters by **Agent calls** and **Client**.

**REST endpoints** (same checks as MCP):
`GET /api/v1/workspaces/{ws}/agent/tools` (list, with `?tools=`),
`POST /api/v1/workspaces/{ws}/agent/call` (`{app, kind, id, args, cursor?,
confirmed?}`), `POST /api/v1/workspaces/{ws}/agent/upload` (`{app, action,
field, filename, content_base64}`), and
`GET|PUT /api/v1/workspaces/{ws}/agent/settings` (admins).

**Over HTTP, built into the server.** `flutics-server` serves MCP (Streamable
HTTP) at `/mcp` on the main origin, on by default (`MCP_SERVER_ENABLED=false`
turns it off; the route then answers 404). It authenticates like the API:
`Authorization: Bearer <personal access token>`, **OAuth access tokens** issued
for `/mcp` (remote clients such as ChatGPT and Grok), or a browser session (with
the CSRF header). Flutics is its own OAuth 2.1 authorization server: RFC 9728/8414
metadata, dynamic client registration, authorization code + PKCE, and refresh
token rotation. See [`docs/connect-remote-mcp.md`](connect-remote-mcp.md).
OAuth tokens are not tied to one workspace: the client chooses the workspace per
tool call (same as PATs without a workspace binding). Re-consent updates scopes
and revokes older tokens for that OAuth client.
Each request builds a fresh MCP server bound to the caller, and tools call the
same API handlers in-process, so RBAC, row-level security, rate limits (600/min
per user for MCP), per-token hourly agent budgets, and audit events match the
REST agent API. It is stateless (no MCP session ids), so any instance behind a
load balancer can answer any request; clients refresh tools with `tools/list`
(stateless mode does not push `notifications/tools/list_changed`).
Cross-origin `/mcp` requests that include a `Bearer` token are authenticated
(cookie-less remote MCP clients); without a bearer, foreign origins are rejected.
A missing token gets `401` with `WWW-Authenticate` and `resource_metadata` pointing
at `/.well-known/oauth-protected-resource/mcp`; `invalid_token` is set only when
a bearer was sent but rejected.

```json
{ "mcpServers": { "flutics": { "url": "https://flutics.example.com/mcp",
  "headers": { "Authorization": "Bearer flt_pat_..." } } } }
```

Remote MCP clients that support OAuth only need the URL `https://flutics.example.com/mcp`.

Create the token in Settings > API tokens (or `POST /api/v1/me/tokens` from a
signed-in session), ideally bound to one workspace with only the scopes the
agent needs (e.g. `agent:read`, `agent:write`, `agent:app:<slug>`, plus
`apps:create`/`apps:update` to publish). `list_workspaces` then shows only that workspace, with the role's
permissions narrowed to the token's scopes. `flutics logout` calls
`DELETE /api/v1/me/tokens/current` with that token so it is revoked server-side
immediately (browser sign-out still deletes the session cookie).

Over HTTP the server has no filesystem access: `publish_app` takes
`manifest` (YAML text) and `files` (`{"src/main.tsx": "...", ...}`) and bundles
them in memory (relative imports and the toolchain packages only; at most 200
files, 1 MB each, 4 MB total). `scaffold_app` returns the files instead of
writing them; the tools do not offer `dir` and reject it. `workspace` is required.

**Local, over stdio.** `flutics mcp` runs the same tools on stdio with the CLI's
login and can read and write a local app directory (`dir`).

```json
{ "mcpServers": { "flutics": { "command": "flutics", "args": ["mcp"] } } }
```

### GitHub repository links (cell mode)

A cell connected to a control plane can publish an app when a linked GitHub
branch is pushed. The cell holds no GitHub credential: it needs
`FLUTICS_CP_ISSUER`, `FLUTICS_CELL_ID`, `FLUTICS_CP_ORG_ORIGIN` (or
`FLUTICS_CP_ADMIN_ORIGIN`) and `FLUTICS_CELL_BILLING_ASSERTION_KEY`, and the
control plane must have its GitHub App enabled. The UI is under Settings →
Workspace → GitHub.

| Route (browser session) | Who |
|---|---|
| `GET /api/v1/org/github`, `POST …/connect` `{"target"}`, `POST …/disconnect` `{"account_id"}` | organization administrator |
| `GET`, `DELETE /api/v1/workspaces/{ws}/repo-links[/{id}]` | `workspaces:update` |
| `POST /api/v1/workspaces/{ws}/repo-links` `{"account_id","repo","branch","directory","app_slug"}` | `workspaces:update` and organization administrator |

- A push publishes the head of the branch: `flutics.yaml` and `src/` of the
  directory, bundled on the server (no npm, at most 200 files, 1 MiB each,
  4 MiB together). The manifest's `slug` must equal the link's `app_slug`.
- Whoever can write to the linked branch can deploy, so what a manifest may
  declare is limited only by the creator's permissions (for example public
  access or open row policies). Protect the branch like production. A link under
  the manifest or `src/` fails the deploy instead of being skipped.
- A manifest with table `hooks`, `migrate` or `post_migrate` is refused (that
  SQL runs at publish as the server database role). Publish it with the CLI
  (`flutics publish --allow-raw-sql` as an instance admin) or install a signed
  marketplace bundle. Query, action and policy SQL is still allowed on push.
- It publishes like `flutics publish` without `--force`, with only
  `apps:create` and `apps:update`. A failure leaves the live version alone; the
  list route shows it and GitHub gets a `flutics/deploy` commit status.
- Each deploy rechecks that the link's creator is still an organization
  administrator with those permissions in the workspace.
- Deleting the app does not delete its link, so the next push creates it again.
- Disconnecting an account does not uninstall the GitHub App; do that in GitHub.

### Meta connections (cell mode)

The control plane's connections broker owns every Meta token. A cell forwards
verified Instagram webhook entries to installed apps that declare the channel,
and sends DMs on their behalf. Both need the same cell configuration as GitHub
links (`FLUTICS_CP_ISSUER`, `FLUTICS_CELL_ID`, `FLUTICS_CP_ORG_ORIGIN` or
`FLUTICS_CP_ADMIN_ORIGIN`, `FLUTICS_CELL_BILLING_ASSERTION_KEY`).

```yaml
permissions: [integrations:send]       # lets the app send, also needs apps:execute
secrets:
  - name: meta_broker
    optional: true                     # broker events are already verified
actions:
  - id: meta_event                     # must be a hook action
    kind: insert_data
    table: events
    hook: { secret: meta_broker }      # or POST …/public/w/{ws}/apps/{slug}/hooks/{id}
    args:
      account_id: {}
      delivery_id: {}
      event: { type: json }
integrations:
  - provider: meta
    action: meta_event
```

- **Inbound (Meta).** `POST /_cell/v1/integrations/events` with a verified `meta`
  delivery runs the declared action as `current_user_kind() = 'hook'` with
  `{"account_id", "delivery_id", "event"}`. `event` is one Meta `entry`
  object, unchanged. The cell records `(org, app, provider, delivery_id)` in
  `flutics.integration_events` (migration `0074`) after the action succeeds, so
  a broker retry is skipped; ids are pruned after 7 days. A failed action is
  retried, so keep the action idempotent too (for example on the Meta message
  id). Route by the account id inside the action, for example against the app's
  `channels.external_account_id`.
- **Outbound.** `POST /api/v1/w/{ws}/apps/{slug}/integrations/meta/messages`
  with an app token and `{"account_id","recipient_id","text"}` (numeric Meta
  ids, text up to 1000 bytes) returns `{"message_id"}`. It requires the
  manifest permission above, `apps:execute` and an account bound to the app's
  workspace. The SDK exposes
  `sendMetaMessage(accountId, recipientId, text)`. The app never sees a Meta
  token; failures are 404 (not connected), 422 (invalid or rejected) or 502
  (reconnect required or delivery unknown).
- **Connect.** The same app token (manifest `integrations:send`, `apps:execute`)
  manages the org's accounts, and connect, connections and disconnect also need
  an organization administrator (a connection belongs to the whole org). All
  three are `POST`s and never return a Meta token:
  - `…/integrations/meta/connect` `{}` → `{"url"}`: an https broker link to open
    in a new tab; the user approves at Meta there.
  - `…/integrations/meta/connections` `{}` → `{"connections":[{"account_id","name"}]}`.
    Poll it after the user returns. An account that appeared at the broker after
    this workspace's `connect` (within an hour) and that no workspace owns is
    bound to the workspace (`flutics.meta_accounts`, migration `0075`). Only
    bound accounts are listed or sent from. Accounts connected before `0075`
    are never claimed: disconnect them (allowed while unowned) and connect again.
  - `…/integrations/meta/disconnect` `{"account_id"}` → `{"ok":true}`; 404 for an
    account owned by another workspace.
  SDK: `connectMeta()`, `listMetaConnections()`, `disconnectMeta(accountId)`.
  Each connect and disconnect is audited. Inbound events still go to every app
  in the org that declares the integration; route by account id.
- The broker provider name is `meta`; one app per org should declare it.

### Push to deploy (stub)

`POST /hooks/git` accepts GitHub-style push webhooks signed with
`X-Hub-Signature-256` (HMAC-SHA256 of the body with `FLUTICS_GIT_WEBHOOK_SECRET`;
the endpoint answers 503 while the secret is unset). It matches the pushed
repository against the `repo_url` recorded by earlier `flutics publish` runs and
inserts a `queued` row into `flutics.deploys` per matching app (or one
`unmatched` row), then returns `202 {"queued": [...], "sha": "..."}`.
A build worker is not part of the MVP; it would check out `sha` and run
`flutics publish --git <repo> --ref <sha>` with a workspace-bound token.

```bash
body='{"ref":"refs/heads/main","after":"<sha>","repository":{"full_name":"acme/vendor-reviews","clone_url":"https://github.com/acme/vendor-reviews.git"}}'
sig=$(printf '%s' "$body" | openssl dgst -sha256 -hmac "$FLUTICS_GIT_WEBHOOK_SECRET" | sed 's/^.* //')
curl -X POST localhost:8080/hooks/git -H "X-Hub-Signature-256: sha256=$sig" -H 'X-GitHub-Event: push' -d "$body"
```

## Reports (aggregate queries)

A query can declare `aggregate:` instead of `sql`, so CRM and ERP apps get sales by month, overdue receivables or pipeline by stage without hand-written SQL:

```yaml
queries:
  - id: sales_by_month
    rate_limit: 120/min
    args: { stage: { type: text, optional: true } }
    aggregate:
      table: deals
      group_by: [stage]
      bucket: { column: closed_at, by: month, as: month }   # day | week | month
      metrics: [{ fn: sum, column: amount, as: revenue }, { fn: count, as: n }]
      filters: [{ column: stage, op: eq, arg: stage }]       # eq ne gt gte lt lte; omitted optional arg = no filter
      limit: 500                                             # default 1000, max 10000
```

Publish validates tables, columns, types (`sum`/`avg` need a numeric column), bucket and aliases, and compiles a read-only `SELECT` that runs like any query: under the app's restricted role with the caller's RLS, with `limit` and the server row/byte caps (`truncated: true` when hit). Run it through the same API, MCP `run_query` and SDK `useQuery` as any query. Optional `require:` on a query limits it to members of a workspace group (as on transactions; table actions are limited by their table's RLS). A query over an imported export view runs with the **exporter's** row policies for the signed-in user; use `require:` when only some groups should run it. Buckets use the database session time zone (UTC). Not supported on external connections.

**Raw SQL at publish.** Table `hooks`, `migrate` and `post_migrate` run as the app's owner role, which cannot switch to the server's role. On self-hosted instances only an **instance admin** may publish them, and only via API/CLI with `allow_raw_sql` / `--allow-raw-sql` (not git deploy, MCP or datasets). On hosted cells only marketplace-signed bundles may contain them; signing keys come from `FLUTICS_MARKETPLACE_URL` (`GET …/marketplace/v1/keys`, default `https://login.flutics.com`). Prefer manifest features over free-form SQL when you can. Deferrable constraint triggers and deferrable exclusion constraints are refused, because they could run app code at commit; deferrable foreign and unique keys are fine.

**Functions in query SQL.** Queries, views, assertions and RLS expressions may call the standard Postgres functions listed in `internal/manifest/sqlfuncs.go`, the `flutics_rt` helpers and functions the app creates in its own `hooks`, `migrate` or `post_migrate`. Validate and publish refuse any other name; an installed app keeps running until its next publish.

An aggregate can also read an **imported export view**: set `table:` to the import's name and declare `columns: { name: type }`; publish checks them against the exporter's declared export columns and RLS still applies.

## Metrics (semantic layer)

An app declares governed metrics in `semantic:` (MetricFlow naming) over its own tables or imported export views, and anyone asks for them by name instead of writing SQL:

```yaml
imports: [sales.line_facts_v1]
semantic:
  models:
    - name: sales_lines
      table: line_facts_v1
      columns: { product_code: text, state: text, ordered_on: date, gross_revenue_minor: bigint }   # imports only
      dimensions: [{ name: product_code, type: categorical }, { name: state, type: categorical }, { name: ordered_on, type: time }]
      measures: [{ name: revenue_minor, agg: sum, column: gross_revenue_minor }]
      time: ordered_on
  metrics:
    - { name: revenue, type: simple, measure: revenue_minor, status: certified }
    - { name: delivery, type: simple, measure: cost_minor, where: { kind: delivery }, requires: [finance] }
    - { name: profit, type: derived, expr: "revenue - delivery", requires: [finance] }   # ratio: numerator / denominator
```

A dimension's name is its column name. Metrics are `simple` (a measure, optional equality `where`), `ratio` or `derived` (`+ - * /` over other metrics, parsed in Go; divisors are `nullif`-guarded). `status` is `draft` (default), `certified` or `deprecated`; `requires` lists groups, and a caller outside them is refused rather than shown a number computed over rows RLS hid.

A measure or metric may set `format: {type: currency, currency: BRL, minor: 2}` (values in minor units), `{type: percent}` (fractions) or `{type: number, decimals}`; `<Metric>` and the MCP `query_metrics` (`formatted` rows) show it instead of raw cents.

Query them with `POST …/apps/{slug}/queries/metrics.query` (also `metrics.list`, `metrics.explain`), the MCP tool `query_metrics` (`op: list|query|explain`; `pricing: {revenue, cost, target_margin}` adds margin and the price change for a target margin) or the SDK `<Metric metric="revenue" by="state" time={{from, to, grain}} />`. Each model becomes one aggregate; aggregates are joined with `FULL OUTER JOIN` on the requested dimensions (every dimension must exist in every model used), the date range is widened to whole `day|week|month` periods, and the result carries `lineage` (status, definition, models, range, warnings, `truncated`). It runs as the caller under RLS with the usual row and byte caps; `explain` returns the generated SQL, never RLS expressions. Internal users only.

**Cost allocation.** `semantic.cost_rules` split a monthly pool metric over a driver metric's shares and store the result as rows, so metrics only ever sum rows:

```yaml
  cost_rules:
    - { id: delivery_by_revenue, kind: delivery, pool: freight_total, driver: revenue, by: [product_code, state] }
```

Add `schedule: hourly` or `schedule: daily` to a rule and the server runs it by itself for the current month, and the previous one during its first three days (no cron, no token), as a system principal with no user and only the groups its own pool and driver metrics `require`; the run replaces its rows like a manual one and is audited as `system`. The app's `cost_entries` and `cost_runs` policies must admit those groups, as they do for finance. Publishing a manifest with `schedule:` therefore lets the app run that job with those groups: treat it as the publisher vouching for it.

`metrics.query` and `metrics.explain` over cost rows flag months with no cost run, or a run with no pool or driver data, in `lineage.warnings` and `lineage.coverage`; the SDK `<Metric>` shows them under the number.

The app declares `cost_entries` (`period date, kind, rule_id, run_id, amount_minor bigint`, plus a column per `by` dimension) and `cost_runs` (`run_id, rule_id, period date, pool_minor bigint, driver_total bigint, entries int, note`). Run it with the action `metrics.cost_run` and `{"period": "2026-11-01", "rule": "<optional id>"}` (the 1st of a month). It runs as the caller, so the pool and driver metrics follow their `requires` and RLS, and writing needs the app's own `insert`/`delete` policies on `cost_entries` and `insert` on `cost_runs`: grant them to finance only. Amounts are integers that sum exactly to the pool (largest remainder). One transaction replaces the rule's rows for that month (the old rows are archived) and records the run; a month with no pool or no driver writes no rows and says why in `cost_runs.note`. Re-running is idempotent. An external scheduler calls the action with an API token for a finance user.

## Comments and notifications

Any row of an app table can carry comments, added from the app with the SDK
(`comments.list(table, id)`, `comments.add(table, id, body)`, `comments.edit(table, id, commentId, body)`, `comments.remove(table, id, commentId)`) over
`GET|POST /api/v1/w/{ws}/apps/{slug}/records/{table}/{id}/comments` and `PATCH|DELETE …/comments/{cid}` (app token,
internal users only, 30 comments per user and app per minute, 4000 characters).
The caller needs app access and a row their own RLS shows; otherwise `404`.
`@person@example.com` in a body notifies that workspace member, but only if the
row is visible to them too. The shell header bell lists the signed-in user's
notifications (`GET /api/v1/me/notifications`, `POST /api/v1/me/notifications/read`
with `{"ids": [...]}`, empty to mark all). Only the author edits (no new mentions) or deletes a comment; delete is soft and
both are audited (`comment.edit`, `comment.delete`). Each user picks how mentions reach them in Settings → Profile (`PUT /api/v1/me/notify-prefs`
with `{"notify_mentions": "in_app" | "email" | "off"}`, default `in_app`). `email` also queues
a mail in the platform email outbox (same sender, quotas, rate limit and retries as app email;
skipped when no sender address is configured). Slack and Teams delivery is not built; see `plans/messaging.html`.

## Events

The platform writes an event log: `app.published`, `app.deleted` and
`action.executed` (action id, kind, affected rows, HTTP status for webhooks,
and `via` for imported actions). Workspace admins (`workspaces:update`) browse it on
the admin **Events** page (filter by type, app or text; click a row for the
JSON payload) or with `GET /api/v1/workspaces/{ws}/events?type=&app=&q=&before=`.

Events go through a small queue interface (`internal/events`: `Publish`,
`Consume`, `Close`) to a persister that writes `flutics.events`. The default is a
transactional outbox (`FLUTICS_EVENTS=outbox`): the event row is inserted into
`flutics.event_outbox` in the same transaction as the action or publish, so an
event exists exactly when the change committed. Every instance runs a
dispatcher that claims rows with `FOR UPDATE SKIP LOCKED` (woken by
`NOTIFY flutics_outbox`, with a 2 s poll as fallback), delivers each event once,
and records `processed_by` and `attempts`; failures retry with backoff up to 8
times (about 7.5 hours), then the row is dead-lettered; it is kept for 7 days
and `POST /api/v1/workspaces/{ws}/events/outbox/{seq}/retry` redrives it.
Processed rows are deleted after 7 days. The persister
sets `flutics.org_id` to the event's own org, so forced RLS accepts events
written by system and agent runs outside a request. `FLUTICS_EVENTS=inprocess`
keeps the old in-memory queue (single instance; buffered events are lost on exit).

## App events

Apps react to each other's changes without a workflow engine. A data action
records business events with `emits:` in its own transaction (a transactional
outbox, `flutics.app_events`), and another app in the same workspace runs one of
its exported actions with a top-level `subscribes:`. Manifest syntax is in
[the app guide](../skills/flutics-app-builder/SKILL.md#events-between-apps) and
[docs/app-events.md](app-events.md).

An app can also run one of its own actions on a timer with `schedules:` (`cron`
or `every`, UTC, service identity with only the declared `groups`); see
[docs/app-events.md](app-events.md#jobs-schedules). On the app detail page,
users with `apps:read` see each schedule's last run; `apps:update` can pause a
schedule or run it once (`GET`/`PATCH`/`POST …/schedules` on the app API).

- Delivery is at least once, one row per event and subscription. Each applied
  call is recorded in the consumer's transaction, so retries do not repeat it.
  `call_webhook` consumers have no transaction and can be called twice. A server
  shutdown does not use up an attempt. `for_each` takes at most 1000 items; a
  longer list goes `dead` at once.
- Removing a subscription parks its waiting deliveries until it is declared
  again. In cell mode one org holds at most two of an instance's four workers.
- Failures retry after about 10 s, 1 min, 5 min, 30 min and 2 h; the sixth
  failed attempt marks the delivery `dead`. Dead deliveries are not retried.
- Deliveries to one app with the same correlation id run in event order. A
  waiting, retrying or paused one holds back later ones; a dead one does not. To keep that
  order, one app's transactions that emit a correlation id commit one at a time.
- The action runs without a user, with only the `groups` the subscription
  declares (the publisher must hold them or `workspaces:update`), and only while
  it is exported and shared with the publishing app.
- Every instance runs the dispatcher (`FOR UPDATE SKIP LOCKED`, woken by
  `NOTIFY flutics_deliveries`, 5 s poll). Metrics:
  `flutics_event_deliveries_total{app_id,action_id,outcome}`,
  `flutics_event_delivery_oldest_pending_seconds` and
  `flutics_event_deliveries_dead`. Dead deliveries log at error level; a backlog
  older than 5 minutes logs a warning.
- Events with nothing waiting or dead are pruned after the `events_days`
  retention window (default 90), with their dedupe keys. Parked deliveries
  expire with them.

Controls, all under `/api/v1/workspaces/{ws}/app-events` and requiring
`workspaces:update`. Payloads are never returned.

| Request | Effect |
| --- | --- |
| `GET …/app-events` | Event types and subscriptions with counters and the oldest pending age |
| `GET /api/v1/w/{ws}/apps/{slug}/app-events` | The same overview for an app token of a user with `workspaces:update` (an automations page); each subscription also has `last_run_at` and `last_status` |
| `GET …/apps/{slug}/app-events/own` | This app's subscriptions and counters (`apps:read`, no payloads) |
| `GET …/apps/{slug}/app-events/own/deliveries` | Recent deliveries to this app and events it published (`status`, `limit`; no payloads) |
| `GET …/app-events/deliveries?status=dead&limit=50` | Deliveries in one status (default `dead`), at most 200 |
| `PATCH …/app-events/subscriptions/{id}` `{"enabled": false}` | Pause or resume; the backlog is kept |
| `POST …/app-events/deliveries/{id}/retry` | Give a `dead` delivery six new attempts, skipping calls already applied |
| `POST …/app-events/events/{id}/replay` | Deliver the event again to every subscription of its type (refused with `409` for queued actions) |

A replay repeats every call, so consumers must recognize it (a unique
`client_ref`, or an assertion that fails with `DUPLICATE`). Webhooks receive it
again.

## Cross-app links and workspace search

An app can be opened from another app and join one workspace-wide search with two optional
top-level manifest keys (server 1.9+):

```yaml
links:                      # record type -> in-app route; quote it, {id} is replaced
  contact: "/contacts/{id}"
search:
  query: search_all         # a query with a text arg `q`; rows: type, id, title, subtitle?
```

The SDK has `openRecord(app, type, id)` (same tab), `recordHref(app, type, id)` (shell URL) and
`search(q, limit?)`. `POST /api/v1/w/{ws}/search {q, limit?}` runs each app's `search.query`
as the caller, so RLS, groups and audience apply, and an app that refuses the caller is left
out. Each app contributes at most 10 rows. Results rank exact title match, title prefix, title
contains, then the rest, and carry the in-app `path` from the app's `links`; failing apps are
listed in `errors`. `GET /api/v1/w/{ws}/links` returns every app's `links`. Both need
`apps:read` (internal users). The shell command palette uses the same endpoint: as you type it
lists matching records (title, subtitle, app · type) after the local pages and actions, and
opening one goes to the app route from its `links:`.

### Declared org groups (marketplace)

Apps and marketplace bundle listings may declare optional top-level `groups:` with
`name` and optional `description` (at most 10 per manifest; names must not
collide with built-in role slugs such as `admin` or `member`). On marketplace
install the cell creates missing org groups by slug when the installer has org
`groups:create`; an existing org group with the same slug is reused and is never
updated or deleted when the app is uninstalled. The install drawer and
`GET /api/v1/org/marketplace/listings/{publisher}/{slug}/groups?version=` show
whether each declared group already exists on the cell.

## Outbound webhooks

`call_webhook` actions send an HTTP request to a host on the webhook allowlist.
Each attempt (sync action or `after_commit` outbox delivery) audits
`app.webhook_call` with hostname, method, outcome, and HTTP status only.

Signed inbound hook actions (`hook: { secret: name }` on an action) are called at
`POST /api/v1/public/w/{ws}/apps/{slug}/hooks/{id}` with a `Flutics-Signature`
over the raw body. Each attempt after the workspace and app resolve audits
`app.hook_call` (outcome, HTTP status, body size, and a reason on denials such as
`invalid_signature` — never the signature header, secret, body, or args).
Unknown workspace or app returns the same opaque **401** and is not audited.
The effective list is the union of `FLUTICS_WEBHOOK_ALLOWLIST` (read-only
bootstrap, shown as such in Settings) and entries saved under Settings →
Allowlists. Workspace admins (`workspaces:update`) edit the workspace list.
Instance admins edit the organization list (every workspace in the org) and
the instance list. Patterns are a host (`resultados.tse.jus.br`), an optional
scheme and path prefix (`https://example.com/hooks/`), or a wildcard subdomain
(`*.example.com`, one or more labels, not the apex, and not a public suffix
such as `*.co.uk`). The egress list is `FLUTICS_EGRESS_ALLOWLIST` union the
instance list only. Instance admins edit it. Workspace and organization rows
cannot widen it. When that list is non-empty, the target must be on it too.
An empty egress list does not add a constraint. Egress does not yet gate
telemetry, registry checks, or object storage.

Redirects are followed (at most 5) and every hop is checked against the same
lists. A hop to a different host drops manifest headers and the Flutics signing
headers. After DNS resolution the connection is pinned to one address. Private,
loopback, link-local, carrier-grade NAT, this-network (`0.0.0.0/8`), IETF
protocol (`192.0.0.0/24`), and benchmark (`198.18.0.0/15`) addresses are
blocked unless that IP (or `localhost`, for loopback) is listed in the env
bootstrap or the instance allowlist. Workspace and organization entries cannot
name those addresses or `localhost`. The client timeout is 10s,
or the action's `limits.timeout` when set (capped by
`FLUTICS_MAX_ACTION_TIMEOUT`).

The action result row is `status`, `content_type`, and `body`. JSON responses
(`application/json` or `*+json`) are parsed (numbers stay exact); other bodies
are UTF-8 text. Bodies larger than `FLUTICS_WEBHOOK_MAX_BODY_BYTES` (default
5 MiB, max 32 MiB) fail the action. `Set-Cookie` and other response headers
are not returned.

URL templates use `{{args.name}}` (also `{{user.id}}`, `{{user.email}}`,
`{{user.name}}`, `{{app.slug}}`). Each slash-separated segment is URL-escaped;
empty, `.`, and `..` segments are rejected. `{{secret:name}}` is inserted raw
from the secret the app declares under `secrets:`.

In a `body`, put each placeholder inside a string; the value is JSON-escaped, so
it stays text and cannot add fields. `{{secret:name}}` is escaped the same way.

```yaml
- id: tse_fetch
  kind: call_webhook
  request:
    method: GET
    url: "https://resultados.tse.jus.br/oficial/{{args.path}}"
  args:
    path: text
```

Each request carries:

| Header | |
|---|---|
| `Flutics-Delivery` | unique id per request (use it to deduplicate) |
| `Flutics-App`, `Flutics-Action` | the app slug and action id |
| `Flutics-Signature` | `t=<unix seconds>,v1=<hex HMAC-SHA256(secret, "<t>.<raw body>")>` (during secret rotation Flutics may send several `v1=` values; accept if any matches) |

The signing secret is the one named by the action's `request.sign`: the app's
declared secret, or else the server's `FLUTICS_SECRET_<NAME>` (`sign: crm_hook`
reads `FLUTICS_SECRET_CRM_HOOK`; not on hosted cells). Without `sign` it is
`FLUTICS_WEBHOOK_SIGNING_SECRET`. During rotation set
`FLUTICS_WEBHOOK_SIGNING_SECRET_PREVIOUS` or `FLUTICS_SECRET_<NAME>_PREVIOUS` so
outbound requests include signatures for both keys; a declared secret is signed
with its current value only. If `sign` names a secret that is not set, the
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

## Secrets vault

Workspace and instance admins manage named secrets under **Settings → Secrets**
(instance admins can pick any workspace scope). Values are encrypted in Postgres
and never returned by the API (metadata, `kind`, `description`, optional
`apps_may_use` on instance secrets, and `used_by` references). Metadata-only
updates use `PATCH` on the same paths. Instance admins may also use
`/api/v1/admin/workspaces/{ws_id}/secrets/{name}`. Apps declare `secrets:` in
`flutics.yaml` and reference `{{secret:name}}` in webhook URLs, headers, and
email templates. For `after_commit` webhooks, enqueue replaces each manifest
`{{secret:name}}` with an opaque per-delivery marker stored in the outbox row;
delivery resolves only those markers (user args cannot forge `{{secret:…}}` at
send time). Sync `call_webhook` actions still resolve secrets when the action
runs. Reseal with `flutics-server -reseal` after rotating `FLUTICS_SECRET`.

### Extending Settings

Other features register pages by adding a file under `web/src/settings/pages/`
(see `web/src/settings/registry.ts`). Each file calls `registerSettingsPage` with
section, key, label, order, visibility, and the React panel. Routes and sidebar
groups are built automatically; no shared list edit is required.

## Transactional email

Transaction actions may include `after_commit: [{email: …}]` steps and optional
`email_templates:`. Mail is queued in `flutics.email_outbox` after commit and sent
by the platform SMTP worker (instance SMTP defaults with optional workspace
override). Configure **Settings → Email** (SMTP host, TLS, vault-backed
password secret, or the instance `mailgun` HTTP provider, from address, test send, delivery log with retry/cancel).
A `transaction` action with only an `after_commit` email step is the
send-email action apps call (including from manifest `schedules:`). Enqueue
validates rendered subject, body, and reply-to; daily quotas return **429**;
missing from-address config returns **503**. Each run audits `app.email_send`.
See [`docs/email.md`](email.md).

## Connections

Queries run on **Flutics Postgres** (the platform database, one schema per app)
unless they name a connection. **Snowflake** connections are registered by an
**instance admin** (Settings → Instance → Connections) and **enabled per workspace**
with an alias (Settings → Workspace → Connections). Apps declare those aliases in
`flutics.yaml`. Queries run through the **Snowflake SQL API v2** (HTTPS), not the
`gosnowflake` driver. **`oauth_user`** connections require each user to connect
via Settings → **My connections**; **`keypair`** connections use a service
user and a PKCS#8 private key in the instance secrets vault. See
[`docs/snowflake.md`](snowflake.md).

**Registry.** Instance admins create global Snowflake connections; workspace admins
enable them with an alias, optional group gate, and role allowlist. OAuth client
secrets are write-only in the **instance vault** (legacy sealed blobs migrate on
startup). Connections live under **Settings** (Workspace and Instance sections);
members see the ones available to them with their status and identity under
Settings → **My connections**.

API: instance admins use `GET|POST /api/v1/admin/connections`,
`PUT|DELETE /api/v1/admin/connections/{id}` and
`POST /api/v1/admin/connections/{id}/test`; workspace admins use
`GET /api/v1/workspaces/{ws}/connections/available`,
`POST /api/v1/workspaces/{ws}/connections/enable`,
`DELETE /api/v1/workspaces/{ws}/connections/{id}` and
`POST /api/v1/workspaces/{ws}/connections/{id}/test`.

**Manifest.**

```yaml
connections:
  - name: warehouse            # must match a registered connection
    kind: snowflake            # "- warehouse" is shorthand for the same

queries:
  - id: revenue_by_region
    connection: warehouse      # omit for Flutics Postgres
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
  whether the signed-in user holds it. Flutics never uses a shared service account.
- **Validation** (`flutics validate`, publish, MCP): the connection must be
  declared in `connections:` (kind `snowflake`); `role`, `warehouse`,
  `database` and `schema` are unquoted Snowflake identifiers and only allowed on
  queries with a connection; the SQL must be one `SELECT` or `WITH … SELECT`
  statement (write, DDL, session, `CALL`, `IDENTIFIER()` and `SYSTEM$` keywords
  are rejected outside literals and quoted names); actions cannot target a
  connection. Arguments are declared and coerced exactly like Postgres queries;
  `:name` binds become `?` parameters (`v:field` path syntax is left alone).
  Snowflake SQL is not parsed or typechecked by Flutics.
- **Publishing** fails with a clear error when a declared connection is not
  registered in the workspace (`connection lakehouse is not registered in this
   workspace (Settings > Workspace > Connections)`), when no warehouse can be resolved, or
  when the warehouse is not in the connection's allowlist.
