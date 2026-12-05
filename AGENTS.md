# AGENTS.md

Instructions for coding agents (Cursor, Claude Code, Codex, etc.) working in this repository.

## Always keep docs current

- **Every change that affects behavior, setup, configuration, the manifest format, the CLI, the API, or the architecture must update `README.md` in the same commit.** If a README (`README.md` or `README.html`) exists in a subdirectory you touch, keep it current too. Stale docs are a bug.
- **Keep the plans in `plans/` current.** When you finish, update `plans/roadmap.html` (move completed items to Done, add anything you found but did not do to Next or Deferred, record notable design decisions in the decision log) and any plan your change touches (`plans/production-readiness.html`, `plans/agent-access.html`, …), including its status in `plans/index.html`.
- **New plans are HTML in `plans/`**, not Markdown: one self-contained file per plan using the shared `plans/plans.css` (no external CDNs, scripts or fonts), linked from `plans/index.html` with a status (Done / In progress / Next / Deferred). Copy the header/nav from an existing plan and add the new page to every plan's nav.
- If you change the manifest format, actions, queries, sharing, or the CLI, also update `skills/flutics-apps/SKILL.md` (the guide other agents use to build Flutics apps).
- Add a screenshot to `docs/screenshots/` when you add or substantially change a page.

## Project map

```
cmd/flutics-server   API + shell origin (:8080) + app content origin (:8081)
cmd/flutics          CLI and MCP server
internal/           manifest, core (publish, runtime, sharing), server (HTTP, SCIM, SSO),
                    rbac, auth, storage, events, db (migrations), seed, testdb
web/                shell SPA (React + antd + Vite) and the app toolchain (import map + SDK)
skills/flutics-apps/ SKILL.md for agents building apps on Flutics
apps/plans/         the plans as a Flutics app (manifest, frontend, generated content)
plans/              HTML plans: index, roadmap + decision log, production readiness, agent access, …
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

## Roadmap items and agent locks

Several agents work this repository at once. The roadmap and the plan
checklists live in the plans app (`main` workspace,
https://app.flutics.com/w/main/apps/plans); the HTML under `plans/` is the prose.

**Read the item in the Plans app first.** The HTML gives the plan, but live
status, notes, blockers and who holds an item are in the app. Over the remote
MCP (`flutics mcp`, or the hosted `/mcp` endpoint) query the `plans` app in the
`main` workspace before you start:

- `get_app` with `{"workspace":"main","slug":"plans"}` — the app, its `url` and current version.
- `run_query` with `list_status` — every item's live status, owner and note
  (`{"workspace":"main","app":"plans","id":"list_status"}`).
- `run_query` with `list_claims` — who holds what, and until when.
- `run_query` with `list_notes` and `plan_slug` — decisions, blockers and
  hand-off notes for that plan.
- `run_query` with `recent_changes` — what other agents changed most recently.

Treat the app as the source of truth when it disagrees with the HTML: the HTML
is regenerated from git, the app has the newest status and notes.

**The Roadmap app is the ticket tracker.** `roadmap` (same workspace) holds the
MDW-### engineering tickets, sprints and history; `plans` holds the plan prose,
item status and notes. When an item has a ticket, keep both current: move the
ticket to `in_progress` when you start and `done` when the work lands, and set
the Plans status in the same pass. A ticket that is `done` while Plans says
`next` (or the reverse) means one of the two was not updated — check the code
and comments before treating the item as open.

**Before starting an item, claim it.** The claim is the lock:

```bash
flutics action plans claim_item --workspace main --args '{
  "item_ref": "roadmap:PR-16",
  "plan_slug": "roadmap",
  "item_key": "PR-16",
  "assignee": "claude-code/worktree-3",
  "lease_minutes": 120
}'
```

- Over MCP: `run_action` with `{"workspace":"main","app":"plans","id":"claim_item","args":{…}}`.
- `ITEM_LOCKED` (HTTP 422) means another agent holds the item: pick a different
  one or wait for the lease to expire. Re-claiming with the same `assignee`
  renews the lease. Leases expire on their own after `lease_minutes` (default
  120).
- The item reference is the plan slug plus the item key (`roadmap:PR-16`,
  `production-readiness:PR-13`); items without a key use a slug of the title.
- **Publish progress** with `set_item_status` (its `note` field carries
  blockers and hand-offs; `add_note` is not an agent tool over MCP), and set
  the status to `in_progress` when you start.
- **Release when you finish** (or hand off):

```bash
flutics action plans release_item --workspace main --args '{
  "item_ref": "roadmap:PR-16",
  "assignee": "claude-code/worktree-3"
}'
```

Never start work on an item whose lease is live for someone else, and never
release a claim you do not hold.

## Ground rules

- **Security model is non-negotiable.** Every app query runs under the app's own restricted Postgres role (`SET LOCAL ROLE app_<id>`) with the user's identity set via `set_config('flutics.*', …)` so RLS applies. Never run app SQL as the server role, never build SQL from user input, never weaken CSP/iframe sandboxing or the separate content origin.
- Secrets (storage keys, SCIM tokens, webhook signing secrets) are write-only: encrypted at rest, never returned by the API, never logged.
- RBAC is scoped to workspaces (`apps:*`, `workspaces:*`, `groups:*`, `users:*`). New endpoints must check permissions and have a test proving non-admins are rejected.
- Keep the UI clean: no explanatory filler, no text that echoes instructions, antd defaults, light and dark mode both checked.
- Keep scope tight. Flutics is an MVP: Postgres-only, no built-in workflow engine (see `plans/roadmap.html`). Don't add features listed as deferred without being asked.
- Commit in small, descriptive commits. Don't rewrite published history.
