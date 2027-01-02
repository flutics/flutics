# Flutics

[![Release](https://img.shields.io/github/v/release/flutics/flutics?label=release)](https://github.com/flutics/flutics/releases/latest)
[![npm](https://img.shields.io/npm/v/flutics?label=npm)](https://www.npmjs.com/package/flutics)
[![PyPI](https://img.shields.io/pypi/v/flutics?label=pypi)](https://pypi.org/project/flutics/)
[![License: ELv2](https://img.shields.io/badge/license-ELv2-blue)](LICENSE)

Internal apps with a declarative backend. An app is a `flutics.yaml` manifest
(tables with row-level security, typed parameterized queries, actions, data
sharing contracts) plus a small React + antd bundle. Flutics migrates the schema,
runs every query as the signed-in user, and serves the app in a sandboxed iframe
inside one shell with a catalog, tabs, a command palette and admin pages.

Roadmap, decision log and plans: [`plans/index.html`](plans/index.html)
(production readiness, scalability, managed hosting, dashboard and sharing,
agent access, Dolibarr).

Release notes: [`CHANGELOG.md`](CHANGELOG.md) (every tag gets a GitHub Release
with its section).

Self-hosting (VPS, AWS, Render, Fly.io, Railway, Kubernetes):
[`docs/hosting/`](docs/hosting/README.md).

Security policy: [`SECURITY.md`](SECURITY.md).

```
cmd/flutics-server  API + shell origin (:8080) + app content origin (:8081)
cmd/flutics       CLI and MCP server (stdio)
cmd/flutics-cloud telemetry collector and release feed (separate deployable)
internal/        manifest, core (publish, runtime, sharing), server (HTTP, SCIM, SSO), rbac, auth, …
web/             shell SPA (React, antd, Vite) and the app toolchain (import map + SDK)
site/            marketing site (static Vite + React; own README, deploys separately)
skills/          Agent Skills for building, testing, operating and migrating apps (see skills/README.md)
apps/plans/      the plans as a Flutics app; MCP agents can update plan status and claim/release item leases (see apps/plans/README.md)
AGENTS.md        rules for agents working on this repo (keep README.md and plans/ current)
plans/           roadmap, decision log and design plans (HTML; open plans/index.html)
```

## Run it

### Docker

```bash
docker compose up --build
# open http://localhost:8080
```

Compose starts Postgres 17 and the Flutics image (Go server + built shell +
toolchain). Seed data is loaded on first start (`FLUTICS_SEED=true`).

### Native

Requirements: Go 1.27.5+, Node 20, Postgres 15+ (a `LOGIN CREATEROLE` role that owns the
Flutics database — not a superuser — because each app gets its own schema and database
role; the optional `pg_trgm` contrib extension, which migration 0070 creates for event
search when the role may; without it the migration logs a warning, skips the trigram
indexes and event search scans). `docker compose` creates this role on a **new**
Postgres volume via `deploy/postgres-init-flutics.sh`; an **existing** volume that was
initialized with `POSTGRES_USER=flutics` keeps that superuser and still works. Postgres cannot
demote that role in place; to leave it, dump and restore into a new volume.

```bash
# "postgres" is your cluster's admin role; use your own if it has another name.
# CREATEDB is only for scripts/dev-reset.sh; the server needs LOGIN and CREATEROLE
psql -U postgres -c "CREATE ROLE flutics LOGIN CREATEROLE CREATEDB PASSWORD 'flutics'"
psql -U postgres -c "CREATE DATABASE flutics OWNER flutics"
(cd web && npm ci && npm run build)          # shell → web/dist, toolchain → web/dist-toolchain (fails if bundles contain eval/CSP patterns)
go build -o bin/flutics-server ./cmd/flutics-server
go build -o bin/flutics ./cmd/flutics
FLUTICS_SEED=true ./bin/flutics-server         # http://localhost:8080
```

Release builds stamp `-ldflags "-X github.com/flutics/flutics/internal/version.Version=v1.9.0"`.
Without it the binaries report the module version, then the short VCS revision
with `-dirty` for uncommitted changes, and only fall back to `0.0.0-dev` when the
build carries neither (a tarball with `-buildvcs=false`).

`scripts/dev-reset.sh` drops and re-seeds the local database and restarts the
server in the background. For shell development, `cd web && npm run dev` serves
the SPA on :5173 with the API proxied to :8080.

Install git hooks before committing (fast checks on changed files: `tsc`, ESLint
`no-undef`, `gofmt`/`go vet`, `web` build when `web/` changes, and 64-character
`@sha256` pins in Dockerfiles):

```bash
git config core.hooksPath .githooks
make hooks   # optional: same as core.hooksPath .githooks
make check   # fast gate: gofmt and go vet on changed packages
sh scripts/testpg-up.sh   # once per host; shared test Postgres
make test-db PKGS="./internal/core/..."   # template DB clone; does not start Postgres
```

Do not bypass hooks with `git commit --no-verify`.

### CLI (npm, PyPI)

`flutics` (CLI and MCP server) and `flutics-server` are published for Linux,
macOS and Windows on x64 and arm64:

```bash
npm i -g flutics flutics-server        # or: npx flutics version
pip install flutics flutics-server     # or: uv tool install flutics
flutics version && flutics-server -version
```

Nothing is compiled at install time. The npm packages are shims around an
optional per-platform package (`@flutics/flutics-linux-x64`, …). The optional
`@flutics/sdk` package has types only. pip installs a
platform wheel that bundles the same Go binary. The Linux binaries are static
(musl), so they run without a matching glibc and the wheels are published for
both `manylinux2014` and `musllinux_1_1`. The installers are generated in
[`packaging/npm`](packaging/npm) and [`packaging/pypi`](packaging/pypi) from the
release binaries; the GitHub Release carries the same files plus `.sha256`.

The server packages ship the binary only: the shell and the app toolchain are
built frontend assets, not Go code. Point `FLUTICS_WEB_DIR` at a built
`web/dist` and `FLUTICS_TOOLCHAIN_DIR` at `web/dist-toolchain` (or run the
container, which bundles both); without them the API, MCP and the content
origin work and `/` answers `503 web shell not built`.

### Release (maintainers)

Origin is the source of truth; maintainers cut releases locally (forks may use
[`.github/workflows/release.yml`](.github/workflows/release.yml)).

1. Bump [`VERSION`](VERSION) and [`CHANGELOG.md`](CHANGELOG.md) on `main`, merge.
2. Tag the release commit: `git tag vX.Y.Z && git push origin vX.Y.Z`.

   The tag triggers [`.github/workflows/release.yml`](.github/workflows/release.yml):
   it runs `govulncheck` and `npm audit`, builds the all-in-one image for
   `linux/amd64`, pushes `X.Y.Z` to `ghcr.io/<owner>/flutics` and scans it with
   Trivy. A HIGH or CRITICAL finding with a fix stops the run there. A clean image
   gets the `X.Y`, `X` and `latest` tags; the run then pulls it back, runs
   the Playwright smoke test, then creates the GitHub Release with the matching
   `CHANGELOG.md` section. It also builds `flutics` and `flutics-server` for
   linux, darwin and windows on amd64/arm64 and attaches them with `.sha256`
   files: linux and windows are cross-compiled with zig as the cgo toolchain,
   darwin is built on Intel macOS runners (cross-compiling arm64 with the SDK
   toolchain) because zig cannot link against the macOS SDK. Only tags trigger
   it, so bumping `VERSION` on `main` does not start a second run; maintainers
   can recover an existing tag with `gh workflow run release.yml -f tag=vX.Y.Z`. The container is still amd64 only; the Dockerfile stages are
   ready for arm64 (`FROM --platform=$BUILDPLATFORM` plus `GOOS`/`GOARCH`), so
   it can be added back as a cross-compiled platform without QEMU emulation.

   The same tag publishes the installers when they are configured:
   `NPM_TOKEN` (a granular token with publish rights on `flutics` and
   `@flutics/*`) for npm with provenance, and trusted publishing for PyPI,
   which stays off until the `PYPI_PUBLISH` repository variable is `true` and
   the `pypi` (flutics) and `pypi-server` (flutics-server) environments are
   added on PyPI — one environment per project, since PyPI rejects two
   otherwise identical pending publishers. Without them the run logs a notice
   and skips that step; nothing else fails.
3. Docker Hub (`flutics/flutics`, or the `DOCKERHUB_IMAGE` repository variable)
   mirrors the same manifest list when `DOCKERHUB_USERNAME` and
   `DOCKERHUB_TOKEN` are set. Without them, or to publish from your machine,
   check out the tag and run:

   ```bash
   IMAGE=example/flutics PUSH=1 make release
   ```

   `scripts/release.sh` requires a clean tree, runs `go vet` and `go test`,
   builds via [`scripts/build-aio.sh`](scripts/build-aio.sh), smoke-tests the
   image (`/healthz` and `flutics-server -version`), then pushes tags `X.Y.Z`,
   `X.Y`, `X`, and `latest` when `PUSH=1`. Omit `PUSH` for a dry run. Set
   `DOCKER='sudo docker'` if your user needs it.

Self-hosters on one VPS: [`docs/hosting/single-host.md`](docs/hosting/single-host.md).

### Deploy on Render

The [`render.yaml`](render.yaml) Blueprint runs the public demo (shell at
`flutics-demo`, content origin at `flutics-demo-content`, marketing site at
`flutics-site`) on Render’s free tier with bundles in Postgres
(`FLUTICS_STORAGE=postgres`).

1. In [Render](https://render.com) → **Account Settings** → **Git Deployment
   Credentials**, connect **Cursor Origin** (not a GitHub mirror if you want
   auto-deploy on push).
2. **New → Blueprint**, select repo `flutics/flutics` from Origin
   (`https://github.com/flutics/flutics`), branch `main`.
3. Set **`FLUTICS_SEED_PASSWORD`** on `flutics-demo` when prompted (`sync: false` in
   the Blueprint).
4. After the first deploy, sign in with the seeded admin email and that password
   (defaults in the seed are for local dev only).

**Migrations.** Embedded SQL migrations apply automatically: each Docker service
runs `preDeployCommand: flutics-server -migrate` before going live, and
`flutics-server` also migrates on startup (Postgres advisory lock `727001`, so
only one instance applies a given migration). New platform tables such as
`flutics.sequences`, `flutics.action_runs`, and `flutics.event_outbox.dead_letter`
ship with the app image; no manual SQL is required.

**Preview environments.** `previews.generation: automatic` gives every pull
request a copy of the environment — both web services, the database and the
static site — at its own `*.onrender.com` URLs, and deprovisions it after 14
days without an update. Previews follow the repository connected in Render, so
connect the GitHub repo (not only the Origin mirror) if you want them on GitHub
PRs. The same commit is also published as a Docker image (below) for local QA.

**Smoke test** after a deploy:

```bash
scripts/render-smoke.sh
```

Or trigger a deploy from the Render dashboard (**Manual Deploy → Deploy latest
commit**) or the [Deploy API](https://render.com/docs/api) when auto-deploy did
not run.

### Local dev sign-in

The seed creates the workspace **Acme Sales** (plus Acme Finance and Acme Ops)
with demo users, groups and the example apps. For local development only:

| | |
|---|---|
| Email | `admin@acme.test` |
| Password | `flutics-dev` (override with `FLUTICS_SEED_PASSWORD`) |

Other seeded users share the same password. Outside local development, enable
`FLUTICS_SEED` only once, with a strong `FLUTICS_SEED_PASSWORD`, to create the
first admin (there is no setup page yet); see
[First admin](docs/hosting/README.md#first-admin-bootstrap).

### Self-hosting

[`docs/hosting/`](docs/hosting/README.md) covers requirements, the two origins
(each needs its own hostname and TLS), configuration, a production checklist,
and step-by-step setups: a single all-in-one Docker image for CyberPanel Docker
Manager ([all-in-one.md](docs/hosting/all-in-one.md)), one VPS with Docker
Compose behind Caddy, nginx or CyberPanel/OpenLiteSpeed
([vps.md](docs/hosting/vps.md)), AWS ECS Fargate with
an ALB and RDS ([aws.md](docs/hosting/aws.md)), Render
([render.md](docs/hosting/render.md)), Fly.io, Railway and Kubernetes
([other-platforms.md](docs/hosting/other-platforms.md)), upgrades and scaling
([operations.md](docs/hosting/operations.md)), hosted read-only checks
([hosted-check.md](docs/operations/hosted-check.md)), shared-cell load testing
([load-test.md](docs/operations/load-test.md)), and backups, restore and DR for
single-host Compose ([backup-restore.md](docs/hosting/backup-restore.md)).
Copy-paste configs
are in `docs/hosting/files/`. Render-specific setup (Blueprint, trusted proxies,
free-tier limits): [render.md](docs/hosting/render.md).

### CI

[Dependabot](.github/dependabot.yml) opens weekly update PRs for Go, npm, Docker
base images and GitHub Actions. Runtime Dockerfiles pin base images by digest.

| Workflow | Trigger | What it does |
| --- | --- | --- |
| [`go.yml`](.github/workflows/go.yml) | every PR and `main` push, and weekly (Mondays 06:00 UTC) | `go vet ./...`, a scan for known Go and npm vulnerabilities, and `scripts/test-db.sh` (every package, test Postgres from `scripts/testpg-up.sh`, fails on database skips); the weekly run also scans the published `latest` image with Trivy (HIGH/CRITICAL, fixable only) |
| [`migrations.yml`](.github/workflows/migrations.yml) | `internal/db/**` changes | Postgres 16 migration integration and server `-migrate` smoke |
| [`release.yml`](.github/workflows/release.yml) | `v*` tag or manual dispatch | `govulncheck` and high-severity npm audit before the image build; server and all-in-one images to GHCR, Trivy scan (HIGH/CRITICAL, fixable only) before the minor, major and `latest` tags move and the image is mirrored to Docker Hub (when its secrets exist); smoke-tested after the push; GitHub Release from `CHANGELOG.md` with CLI binaries for all six platforms, plus the npm and PyPI packages |

`scripts/e2e-docker.sh` signs in to a built image and fails on page or console errors.
Run it locally after `docker build`; set `FLUTICS_E2E_KEEP=1` to keep the containers
running after the test.

### Tests

```bash
sh scripts/testpg-up.sh && sh scripts/test-db.sh   # DB tests SKIP under plain `go test ./...`
scripts/test-migrations-postgres.sh  # Postgres 16-docker: all migrations, upgrade from pre-0055, flutics-server -migrate
```

S3 tests also run against a real S3-compatible endpoint when one is reachable
(`FLUTICS_TEST_S3_ENDPOINT`, default `http://127.0.0.1:9000` with MinIO's
`minioadmin`/`minioadmin`; override with `FLUTICS_TEST_S3_ACCESS_KEY_ID` /
`FLUTICS_TEST_S3_SECRET_ACCESS_KEY`). Without one they skip; a fake S3 server
test always runs.

Each package creates its own `flutics_test_*` database. Tests skip (not fail) if
Postgres is unreachable, so check the output says `ok`, not `skipped`.

On macOS, set `FLUTICS_AIO_PG_AUTH_TEST=0` to skip the all-in-one entrypoint
tests: they start a Postgres with `pg_ctl` and only pass with Linux Postgres
tooling. The S3 test only checks that something listens on the endpoint, so
point `FLUTICS_TEST_S3_ENDPOINT` at a free port (or a real MinIO) if another
service owns `:9000`.

### Docker smoke test

After `docker build`, run the Playwright smoke test against the image:

```bash
docker build -t flutics:pr2 .
scripts/e2e-docker.sh          # or: make e2e-docker
```

It starts a throwaway Postgres and the image on `:18080`, signs in as
`admin@acme.test`, loads the shell and fails on uncaught page errors or console
errors. Run `cd web && npx playwright install chromium` once per machine.

The all-in-one image (`scripts/build-aio.sh`, the one released to Docker Hub)
runs its own Postgres, so test it with `FLUTICS_E2E_AIO=1`:

```bash
FLUTICS_E2E_AIO=1 FLUTICS_E2E_IMAGE=flutics/flutics:1.7.6 scripts/e2e-docker.sh
```

It creates the first admin from `FLUTICS_E2E_EMAIL` and `FLUTICS_E2E_PASSWORD`
instead of seeding a demo workspace, and does not start a database container.

## Build an app

**Hosted cell org (e.g. `https://demo.flutics.com`):**

```bash
go build -o flutics ./cmd/flutics
flutics login --url https://demo.flutics.com   # browser OAuth; or flutics login --url … --token flt_pat_…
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
**Settings → Workspace → Connections**. See [`docs/config-as-code.md`](docs/config-as-code.md).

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
[`skills/flutics-app-builder/SKILL.md`](skills/flutics-app-builder/SKILL.md); testing, MCP operations and Dolibarr migrations are in the other [agent skills](skills/README.md). The JSON Schema is
served at `GET /api/v1/manifest/schema`.

### Building apps

Use the [agent skills](skills/README.md) to scaffold, wire,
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
[`skills/flutics-app-builder/design.md`](skills/flutics-app-builder/design.md).
Screen layout guidance for agents lives in the same file.
With `FLUTICS_SEED=true`, the dev seed creates the Acme org, workspaces, users
and groups only; publish your own apps into **Acme Sales** to try them in the
shell.

### Localization

The shell and built-in apps support English (`en`) and Brazilian Portuguese (`pt-BR`). The active locale is the user's saved preference (`PUT /api/v1/me/prefs` with `locale: "en" | "pt-BR" | ""`), otherwise the browser/OS `Accept-Language` / `navigator.languages`, otherwise English. Users pick **System default**, **English**, or **Português (Brasil)** in **Settings → Profile → Language**. Core emails use the recipient's preference (password reset also honors the request's `Accept-Language`).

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
token rotation. See [`docs/connect-remote-mcp.md`](docs/connect-remote-mcp.md).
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
can `POST …/events/outbox/{seq}/retry`). See [`plans/transactions.html`](plans/transactions.html).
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
- OIDC SSO: one instance-wide provider (Settings → Instance → Single sign-on & SCIM, or `platform.yaml`) signs people in for every workspace at `/sso/_/login`, falling back for workspaces that still have their own provider. PKCE, state, nonce; JIT provisioning; optional "require SSO". Optional **groups claim** (ID token array claim, usually `groups`) updates `source=oidc` group memberships on sign-in; local, SCIM, and Google directory groups are never modified. **IdP group rules** map a directory group to a workspace and role, are re-evaluated on sign-in, SCIM changes and `flutics apply`, and revoke only memberships they created — manual grants and groups survive. Instance-wide **SSO email domains** drive `POST /api/v1/auth/discover` on the sign-in page (domain-only; rate-limited with other `POST /api/v1/auth/*` routes). OIDC discovery and token exchange apply the same private/loopback/link-local address blocklist as outbound webhooks. See [docs/sso.md](docs/sso.md).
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
  **OIDC groups claim** and/or **Google directory sync** ([docs/sso.md](docs/sso.md)). SCIM `POST /Groups` links an existing workspace group when `externalId` or a case-insensitive `displayName` matches a local group (for example one created by a marketplace install). SCIM cannot deactivate the last active instance admin: suspending an instance admin locks the admin rows, rechecks for another active admin, and commits the status change with any membership removal in one transaction, so concurrent deactivations cannot remove them all; suspending anyone else takes no admin-wide lock.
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
- **Connections broker events** (`POST /_cell/v1/integrations/events`, cell mode): events the control plane forwards, signed with its key ([cell contract](docs/cell-contract-v1.md) section D). The `github` handler is registered when the cell can call the control plane. The `meta` handler delivers verified entries to every installed app in the org that declares `integrations: [{provider: meta, action}]`, once per `delivery_id` (`flutics.integration_events`, migration `0074`); other providers get `501`.
- **Operator logs** (`GET /_cell/v1/operator/logs`, cell mode + cell admin Bearer token): query persisted access and error logs (not exposed on `/api/v1`).
- **Org sample-stack job** (`POST|GET|PATCH /_cell/v1/orgs/{slug}/sample-stack`, cell mode + cell admin Bearer token): job record for the control-plane sample-stack install (`flutics.org_sample_stack_jobs`, migration `0076`; see [cell contract](docs/cell-contract-v1.md)). The cell stores status and log text only. PATCH may re-report `running` with appended log while the install is in progress.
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
  General**. See [Extending Settings](#extending-settings).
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
  the previous key (see [Secret rotation](#secret-rotation)).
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
[the app guide](skills/flutics-app-builder/SKILL.md#events-between-apps) and
[docs/app-events.md](docs/app-events.md).

An app can also run one of its own actions on a timer with `schedules:` (`cron`
or `every`, UTC, service identity with only the declared `groups`); see
[docs/app-events.md](docs/app-events.md#jobs-schedules). On the app detail page,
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
[docs/plans/redis-sse.md](docs/plans/redis-sse.md).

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
See [`docs/email.md`](docs/email.md).

## Connections

Queries run on **Flutics Postgres** (the platform database, one schema per app)
unless they name a connection. **Snowflake** connections are registered by an
**instance admin** (Settings → Instance → Connections) and **enabled per workspace**
with an alias (Settings → Workspace → Connections). Apps declare those aliases in
`flutics.yaml`. Queries run through the **Snowflake SQL API v2** (HTTPS), not the
`gosnowflake` driver. **`oauth_user`** connections require each user to connect
via Settings → **My connections**; **`keypair`** connections use a service
user and a PKCS#8 private key in the instance secrets vault. See
[`docs/snowflake.md`](docs/snowflake.md).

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

## Scaling out

Any number of `flutics-server` instances can share one Postgres database. All
shared state is in Postgres (or Redis for rate limits); nothing depends on
sticky sessions.

| Concern | How instances coordinate |
|---|---|
| Sessions, tokens, settings, apps | rows in Postgres (sessions and PATs are stored hashed) |
| Rate limits | Postgres unlogged table (default) or Redis/Valkey (`REDIS_URL`); GCRA, one atomic statement per check |
| Events | transactional outbox, claimed with `SKIP LOCKED`; each event is delivered once ([Events](#events)) |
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
[`docs/hosting/observability/README.md`](docs/hosting/observability/README.md).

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
[`docs/hosting/operations.md`](docs/hosting/operations.md)
and [`docs/hosting/examples/docker-compose-watchtower.yml`](docs/hosting/examples/docker-compose-watchtower.yml).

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

## Marketing site

`site/` is the public landing page (static Vite + React, light and dark,
reduced-motion aware). It builds and deploys separately from the product; set
`VITE_SITE_URL` (e.g. `https://flutics.example.com`) and `VITE_APP_URL`
(`https://app.flutics.example.com`) at build time; `VITE_CONTACT_URL` is optional
(contact links are hidden when it is unset). Pricing, comparison and FAQ content
live in `site/src/data/`. Photo credits: `site/CREDITS.md`. See
[`site/README.md`](site/README.md).

**Deploy.** Build with `npm run build` in `site/` and upload `dist/` to any static
host (for example Cloudflare Pages with `npx wrangler pages deploy`). This repo
does not include a GitHub Actions workflow that deploys the marketing site. The
Render static site in `render.yaml` is an alternative host, not a second production
target.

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
  after it (see [backup-restore.md](docs/hosting/backup-restore.md)).
- ALB target group health check: `/readyz`; deregistration delay ≥
  `FLUTICS_DRAIN_DELAY`. Details in [Scaling out](#scaling-out).
- WAF on CloudFront/ALB for coarse rate limiting at the edge. CloudWatch logs and
  metrics come from structured logs.

Step by step (ALB host rules, task definition, RDS roles, S3 policy, autoscaling):
[`docs/hosting/aws.md`](docs/hosting/aws.md).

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

Details: [`docs/hosting/operations.md`](docs/hosting/operations.md#secret-rotation).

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
| `GOMEMLIMIT` | 75% of the container's memory cap when there is one; set it to override. See [load-test.md](docs/operations/load-test.md#cpu--memory) |
| `FLUTICS_DISABLE_RATE_LIMIT` | turns off all rate limits (tests only) |
| `FLUTICS_SEED`, `FLUTICS_SEED_PASSWORD` | dev/demo seed into the default org (no-op when demo data or a legacy `acme` org already exists); off in production; skipped when `FLUTICS_CELL_MODE` is on |
| `FLUTICS_INSECURE_COOKIES` | drop the `Secure` cookie flag (plain-http hosts other than localhost) |
| `FLUTICS_CELL_MODE`, `FLUTICS_CELL_BASE_DOMAIN`, … | off; see [docs/cell-contract-v1.md](docs/cell-contract-v1.md). When on, tenant UI/API/MCP requests resolve org from `Host: {slug}.{FLUTICS_CELL_BASE_DOMAIN}`; OAuth/MCP metadata uses that org origin (not `FLUTICS_PUBLIC_URL`). **Apps need `FLUTICS_CONTENT_BASE_DOMAIN`**: a bare domain on a different registrable domain; each org's apps load from `https://{slug}.{FLUTICS_CONTENT_BASE_DOMAIN}`, so point a wildcard DNS record and TLS certificate for it at the content listener (`FLUTICS_CONTENT_ADDR`, `:8081`), preserving `Host`. `FLUTICS_CP_ADMIN_ORIGIN` and `FLUTICS_CP_ADMIN_TOKEN` let the cell call `POST /admin/v1/orgs/{slug}/members` for Settings → Add user enrollment links. If enrollment fails after the user is added locally, `POST /api/v1/workspaces/{slug}/users` returns HTTP 207 with `added`, `steps`, and `warnings` (never a hard error when the member exists). `/healthz` and `/_cell/v1/*` (except handoff) bypass host lookup. |
| `FLUTICS_CELL_MASTER_KEY`, `FLUTICS_CELL_MASTER_KEY_PREVIOUS` | Cell mode only: 32-byte KEK (base64, hex, or raw) wrapping per-org DEKs. Required in production when `FLUTICS_CELL_MODE` is on. Optional previous key during KEK rotation; call `POST /_cell/v1/kek/rewrap` before dropping it. |
| `FLUTICS_CELL_DELETED_PURGE` | off; cell mode only. When `true`, the daily job hard-deletes archived app rows past the 30-day window for every active org. Self-hosted (non-cell) behavior is unchanged. Use `flutics-server -purge-count` while this is off to preview counts. |
| `FLUTICS_MANAGED_POLICY` | `self` (default); `operator` reserved for cloud-managed cells (locks instance settings UI in a later release). Default `self` preserves today’s behavior. |
| `FLUTICS_OPERATOR_LOG_STORE` | on when Postgres is available; set `off` to skip persisting operator logs. Captures `http.access` and ERROR logs via a slog tee (secrets redacted; no bodies). |
| `FLUTICS_OPERATOR_LOG_RETENTION_DAYS` | 7; trims operator log rows by age and caps at 50k rows. |
| `FLUTICS_MARKETPLACE_URL` | `https://login.flutics.com`; public catalog origin for Settings → Marketplace and `GET /marketplace/v1/*` (HTTPS only, except loopback for tests). Signing keys are fetched from `/marketplace/v1/keys`. |
| `FLUTICS_MARKETPLACE_AUTO_UPDATE_INTERVAL` | `1h`; Go duration between catalog polls for marketplace app updates (`0` disables). |

## License

Flutics is source-available under the [Elastic License 2.0](https://www.elastic.co/licensing/elastic-license); the full text is in [LICENSE](LICENSE).
