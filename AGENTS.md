# AGENTS.md

Instructions for coding agents working in this repository.

## Engineering standards

1. **Subtract before you add:** delete dead code and weight first; smallest diff that solves the problem; no speculative abstractions, one-caller wrappers, or unnecessary layers.
2. **Model the domain:** define core types and data shapes first; encode stateful logic in types, state machines, or tables/registries instead of scattered conditionals; make illegal states unrepresentable.
3. **Boundary discipline and low reader load:** validate and parse external input at system boundaries; trust internal types; keep business logic pure; shrink mutable scope.
4. **Fix root causes and prove it works:** trace bugs to the first point of failure (guards only for legitimate states); test observable behavior, not internals; verify against the real build/test artifact, not “it compiles”.
5. **Migrate callers then delete legacy APIs:** no throwaway compatibility shims; migrate and delete in one wave.
6. **Encode lessons in structure:** prefer lints, types, tests, or scripts over more prose rules.
7. **Lean PRs and autonomy:** make reversible choices without blocking; open PRs ready for review titled `type(scope): subject` with a concise body (≤40 lines: Why, What changed, Scope, Verification).

## Repo hygiene

- Git author `flutics <354431609+flutics@users.noreply.github.com>`; no co-author trailers; never `git commit --no-verify`.
- Product name is **Flutics** in public copy, UI, seed data, and demos; no personal names or personal domains.
- Keep the UI clean: no filler copy; antd defaults; check light and dark mode.

## Always keep docs current

- **Every change that affects behavior, setup, configuration, the manifest format, the CLI, the API, or the architecture must update `README.md` in the same commit.** If a README (`README.md` or `README.html`) exists in a subdirectory you touch, keep it current too. Stale docs are a bug.
- **Keep the plans in `plans/` current.** When you finish, update `plans/roadmap.html` (move completed items to Done, add anything you found but did not do to Next or Deferred, record notable design decisions in the decision log) and any plan your change touches (`plans/production-readiness.html`, `plans/agent-access.html`, …), including its status in `plans/index.html`.
- **New plans are HTML in `plans/`**, not Markdown: one self-contained file per plan using the shared `plans/plans.css` (no external CDNs, scripts or fonts), linked from `plans/index.html` with a status (Done / In progress / Next / Deferred). Copy the header/nav from an existing plan and add the new page to every plan's nav.
- If you change the manifest format, actions, queries, sharing, CLI, MCP behavior, or testing workflow, also update the matching skill under `skills/` (`flutics-app-builder`, `flutics-testing-and-review`, `flutics-mcp-operator`, `flutics-dolibarr-migration`).
- Add a screenshot to `docs/screenshots/` when you add or substantially change a page.

## Project map

```
cmd/flutics-server   API + shell origin (:8080) + app content origin (:8081)
cmd/flutics          CLI and MCP server
cmd/flutics-cloud    control-plane binaries (also maintained in flutics-cloud repo)
internal/            manifest, core (publish, runtime, sharing), server (HTTP, SCIM, SSO),
                     rbac, auth, storage, events, db (migrations), seed, testdb
web/                 shell SPA (React + antd + Vite) and the app toolchain (import map + SDK)
site/                public marketing site (Cloudflare Pages)
skills/              Agent Skills (SKILL.md): build, test, operate and migrate Flutics apps
apps/plans/          the plans as a Flutics app (manifest, frontend, generated content)
plans/               HTML plans: index, roadmap + decision log, production readiness, agent access, …
```

## Git hooks

Run **`make hooks`** once per clone (`git config core.hooksPath .githooks`). The
pre-commit hook typechecks/lints only **staged** paths under `web/`, runs
`gofmt` and `go vet` on changed Go packages, and runs `npm run build` in
`web/` when anything under `web/` is staged. **Never use `git commit
--no-verify`.**

## Build and test

```bash
(cd web && npm ci && npm run build)
go build ./... && go vet ./...
go test ./...            # needs Postgres; tests SKIP (not fail) without it, so confirm "ok"
scripts/dev-reset.sh     # re-seed local DB and restart the dev server
```

Go 1.27 is the local toolchain. Run `go mod tidy` normally and commit the result; then run `go mod verify`.

## Docker and Playwright

After building the Docker image, validate it with the Playwright smoke test
before calling the build done:

```bash
docker build -t flutics:pr2 .
scripts/e2e-docker.sh          # or: make e2e-docker
```

The script starts a throwaway Postgres and the image on `:18080`, signs in as the
seeded admin, loads the shell and fails on uncaught page errors or console
errors. Run `cd web && npx playwright install chromium` once per machine.
Override the image, ports or password with `FLUTICS_E2E_IMAGE`,
`FLUTICS_E2E_PORT`, `FLUTICS_E2E_CONTENT_PORT`, `FLUTICS_E2E_EMAIL` and
`FLUTICS_E2E_PASSWORD`. Set `FLUTICS_E2E_KEEP=1` to leave the containers and
network running (they are removed on exit otherwise, which is why nothing shows
up in Docker Desktop).

The released image is the all-in-one build (`scripts/build-aio.sh`), which runs
its own Postgres and requires a bootstrap admin. Test it with `FLUTICS_E2E_AIO=1`:

```bash
FLUTICS_E2E_AIO=1 FLUTICS_E2E_IMAGE=flutics/flutics:1.7.6 scripts/e2e-docker.sh
```

Pull requests get the same check automatically in
`.github/workflows/pr-image.yml` (build the image, then run the smoke test).

The public marketing site has its own Playwright capture: `cd web && npm run
test:site` builds `site/`, serves `dist/`, and writes the hero, product and
full-page screenshots to `docs/screenshots/23-25`.

## Releases and deploys

- **Images.** `scripts/release.sh` publishes to Docker Hub from a maintainer
  machine. Pushing a `vX.Y.Z` tag runs `.github/workflows/release.yml`, which
  publishes the multi-arch all-in-one image to GHCR, mirrors it to Docker Hub
  when the Docker Hub secrets exist, smoke-tests the pushed image and creates the
  GitHub Release from `CHANGELOG.md`. Every user-visible change needs a
  `CHANGELOG.md` entry under `Unreleased`.
- **PR images.** Same-repo PRs get `ghcr.io/<owner>/flutics:pr-<number>` with the
  `docker run` command in a comment, and Render preview environments build the
  PR branch (see `render.yaml`).
- **Site.** `.github/workflows/site.yml` deploys `site/` to Cloudflare Pages on
  `main` and posts a preview URL on PRs. Without the Cloudflare secrets it
  builds and skips the deploy.
- **Prod.** `app.flutics.com` runs `flutics/flutics:latest`; Render auto-deploys
  the demo from `render.yaml` on every commit. `Dockerfile.aio` (all-in-one)
  is built `FROM` the `Dockerfile` (two-process) image, so the web bundle and
  the Go binaries are compiled once; the release publishes both.
- **Keep images slim.** Runtime stages carry only what the server needs at
  runtime: no `git`, no CLI binary, no build tooling. Check the size with
  `docker save <image> | wc -c` before and after a change.

## Ground rules

- **Security model is non-negotiable.** Every app query runs under the app's own restricted Postgres role (`SET LOCAL ROLE app_<id>`) with the user's identity set via `set_config('flutics.*', …)` so RLS applies. Never run app SQL as the server role, never build SQL from user input, never weaken CSP/iframe sandboxing or the separate content origin.
- Secrets (storage keys, SCIM tokens, webhook signing secrets) are write-only: encrypted at rest, never returned by the API, never logged.
- RBAC is scoped to workspaces (`apps:*`, `workspaces:*`, `groups:*`, `users:*`). New endpoints must check permissions and have a test proving non-admins are rejected.
- Keep the UI clean: no explanatory filler, no text that echoes instructions, antd defaults, light and dark mode both checked.
- Keep scope tight. Flutics is an MVP: Postgres-only, no built-in workflow engine (see `plans/roadmap.html`). Don't add features listed as deferred without being asked.
- Commit in small, descriptive commits. Don't rewrite published history.
