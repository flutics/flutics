# Development, testing and release

How to build, run, test and release Flutics.

## Project layout

```
cmd/flutics-server  API + shell origin (:8080) + app content origin (:8081)
cmd/flutics       CLI and MCP server (stdio)
cmd/flutics-cloud telemetry collector and release feed (separate deployable)
internal/        manifest, core (publish, runtime, sharing), server (HTTP, SCIM, SSO), rbac, auth, …
web/             shell SPA (React, antd, Vite) and the app toolchain (import map + SDK)
site/            bundled marketing-site copy (live site lives in flutics-site)
skills/          Agent Skills for building, testing, operating and migrating apps (see skills/README.md)
apps/plans/      the plans as a Flutics app; MCP agents can update plan status and claim/release item leases (see apps/plans/README.md)
AGENTS.md        rules for agents working on this repo (keep README.md and plans/ current)
plans/           roadmap, decision log and design plans (HTML; open plans/index.html)
```

## Native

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

Release builds stamp `-ldflags "-X github.com/flutics/flutics/internal/version.Version=v1.18.0"`.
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

## CLI (npm, PyPI)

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
[`packaging/npm`](../packaging/npm) and [`packaging/pypi`](../packaging/pypi) from the
release binaries; the GitHub Release carries the same files plus `.sha256`.

The server packages ship the binary only: the shell and the app toolchain are
built frontend assets, not Go code. Point `FLUTICS_WEB_DIR` at a built
`web/dist` and `FLUTICS_TOOLCHAIN_DIR` at `web/dist-toolchain` (or run the
container, which bundles both); without them the API, MCP and the content
origin work and `/` answers `503 web shell not built`.

## Local dev sign-in

The seed creates the workspace **Acme Sales** (plus Acme Finance and Acme Ops)
with demo users and groups. For local development only:

| | |
|---|---|
| Email | `admin@acme.test` |
| Password | `flutics-dev` (override with `FLUTICS_SEED_PASSWORD`) |

Other seeded users share the same password. Outside local development, enable
`FLUTICS_SEED` only once, with a strong `FLUTICS_SEED_PASSWORD`, to create the
first admin (there is no setup page yet); see
[First admin](hosting/README.md#first-admin-bootstrap).

## Release (maintainers)

Origin is the source of truth; maintainers cut releases locally (forks may use
[`.github/workflows/release.yml`](../.github/workflows/release.yml)).

1. Bump [`VERSION`](../VERSION) and [`CHANGELOG.md`](../CHANGELOG.md) on `main`, merge.
2. Tag the release commit: `git tag vX.Y.Z && git push origin vX.Y.Z`.

   The tag triggers [`.github/workflows/release.yml`](../.github/workflows/release.yml):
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
   builds via [`scripts/build-aio.sh`](../scripts/build-aio.sh), smoke-tests the
   image (`/healthz` and `flutics-server -version`), then pushes tags `X.Y.Z`,
   `X.Y`, `X`, and `latest` when `PUSH=1`. Omit `PUSH` for a dry run. Set
   `DOCKER='sudo docker'` if your user needs it.

Self-hosters on one VPS: [`docs/hosting/single-host.md`](hosting/single-host.md).

## Deploy on Render

The [`render.yaml`](../render.yaml) Blueprint runs the public demo (shell at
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

## CI

[Dependabot](../.github/dependabot.yml) opens weekly update PRs for Go, npm, Docker
base images and GitHub Actions. Runtime Dockerfiles pin base images by digest.

| Workflow | Trigger | What it does |
| --- | --- | --- |
| [`go.yml`](../.github/workflows/go.yml) | every PR and `main` push, and weekly (Mondays 06:00 UTC) | `go vet ./...`, a scan for known Go and npm vulnerabilities, and `scripts/test-db.sh` (every package, test Postgres from `scripts/testpg-up.sh`, fails on database skips); the weekly run also scans the published `latest` image with Trivy (HIGH/CRITICAL, fixable only) |
| [`migrations.yml`](../.github/workflows/migrations.yml) | `internal/db/**` changes | Postgres 16 migration integration and server `-migrate` smoke |
| [`release.yml`](../.github/workflows/release.yml) | `v*` tag or manual dispatch | `govulncheck` and high-severity npm audit before the image build; server and all-in-one images to GHCR, Trivy scan (HIGH/CRITICAL, fixable only) before the minor, major and `latest` tags move and the image is mirrored to Docker Hub (when its secrets exist); smoke-tested after the push; GitHub Release from `CHANGELOG.md` with CLI binaries for all six platforms, plus the npm and PyPI packages |

`scripts/e2e-docker.sh` signs in to a built image and fails on page or console errors.
Run it locally after `docker build`; set `FLUTICS_E2E_KEEP=1` to keep the containers
running after the test.

## Tests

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

## Docker smoke test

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
FLUTICS_E2E_AIO=1 FLUTICS_E2E_IMAGE=flutics/flutics:1.18.0 scripts/e2e-docker.sh
```

It creates the first admin from `FLUTICS_E2E_EMAIL` and `FLUTICS_E2E_PASSWORD`
instead of seeding a demo workspace, and does not start a database container.

## Marketing site

The live marketing site is the separate
[`flutics-site`](https://github.com/flutics/flutics-site) repository. This repo
keeps a static Vite + React copy in `site/` that `render.yaml` and
`npm run test:site` still build; it deploys separately from the product. Set
`VITE_SITE_URL` (e.g. `https://flutics.example.com`) and `VITE_APP_URL`
(`https://app.flutics.example.com`) at build time; `VITE_CONTACT_URL` is optional
(contact links are hidden when it is unset). The bundled copy is kept for the
Render layout and the Playwright site capture; the live landing, pricing and docs
copy lives in `flutics-site`. Photo credits: `site/CREDITS.md`. See
[`site/README.md`](../site/README.md). Build with `npm run build` in `site/`.
