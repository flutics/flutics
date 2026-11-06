# Folders + Sharing — Phase 1 Implementation Notes

Branch: `folders/phase1` in /home/node/.openclaw/workspace-turtule/meadow
Spec: `FOLDERS_DESIGN_REVIEW.md` (branch docs/folders-design-review) — §3 data model, §4 permissions, §5 API, §6 MCP, §7 migration, §8 security, §10 phasing, §11 decision log.
Started: 2026-11-05 22:43 CET. Ponytail full mode active.

## Status log
- [x] Read AGENTS.md, ponytail skill, design review. Branch folders/phase1 exists at origin/main.
- [x] Env: Go 1.26 at /home/node/.local/go/bin; no gcc → zig 0.13.0 installed at ~/.local/bin/zig, build with CGO_ENABLED=1 CC="zig cc -target x86_64-linux-gnu" (pg_query_go needs cgo). Baseline `go build ./...` OK.
- [x] Test Postgres 18.6 running at 127.0.0.1:18432 (embedded-postgres npm binaries, ~/.local/pgtest, data dir ~/.local/pgtest/data; restart: `~/.local/pgtest/node_modules/@embedded-postgres/linux-x64/native/bin/pg_ctl -D ~/.local/pgtest/data -o "-p 18432 -k /tmp -c listen_addresses=127.0.0.1" -l ~/.local/pgtest/pg.log start`). MEADOW_TEST_DATABASE_URL=postgres://postgres@127.0.0.1:18432/postgres?sslmode=disable → DB tests run, migration IS DB-verifiable.
- [x] Baseline `go test ./...` @ origin/main: FAIL internal/server TestContentOrigin (261s pkg) and FAIL internal/updater TestSnapshotDBForceRLSFullDump (pg_dump absent in container) — PRE-EXISTING, unrelated. All other packages ok.
- [x] Key code facts: routes table `{method,path,authKind,perm,handler}` in routes.go buildRoutes; {ws} middleware 404s non-members (server.go ~540-570) → needs shared-principal mode; AppClaims JWT 5min (auth.go); Identity.Kind flows to meadow.user_kind GUC in beginSession (runtime.go ~180) via LoadIdentityForUser (audience.go:506) — A9 = set Kind='shared' for non-member non-external; rls_kind.go already parses current_user_kind() predicates; delivery signed URLs HMAC (deliveries.go ~189); RemoveMember (directory.go ~190) needs shares+pins cascade; workspaces settings = columns on meadow.workspaces; PG17 target, `nulls not distinct` precedent in 0004; audit via s.Audit(ctx, wsID, actorID, actor, action, target, meta).
- [x] Migration 0038 — commit 1f2c773. All SQL constraints verified against live PG18: depth-5 (create + subtree move), cycle, unique-name-per-parent (nulls not distinct), num_nonnulls, public XOR subject/level, level enum, dup share/public.
- [x] Core folders + shares service — commit 42069da (internal/core/folders.go, app_shares.go; RemoveMember cascades shares+pins+epoch; AppInfo.folder_id; SharesForUser projection). Core tests green.
- [x] Server routes — commit 53f5835 (folders CRUD/move, shares, me/shared, pins, sharing-settings; audit both workspaces; granter authority Admin-or-creator). Server tests green (TestFolderRoutesPerms, TestShareRoutesAuthorityAndAudit, TestMeSharedProjection, TestPinsHTTP).
- [x] A9 identity prerequisite — commit b349ca9: LoadIdentityForUser runs a non-member non-external user as `shared`.
- [x] appAccess unification + shared principal — single `internal/server/access.go:appAccess` now backs rtCall, rtAppAccess and ensureAppRuntimeAccess. Share-only principals get `Ctx.Shared`, empty `Perms`, an exact-path allowlist (`GET {ws}`, app token, queries, actions) and 404 everywhere else (§8g-1).
- [x] Revocation epoch — `AppClaims.Epoch` (`ep`) is checked against `workspaces.shares_epoch` in authenticate; delivery and file HMAC signatures include the epoch and verify against current state. Revoke/member removal therefore kill live app JWTs and signed URLs on the next request (A3/A4).
- [x] MCP — `list_apps` is compact (id, slug, name, workspace, folder_path, shared_from, version, updated_at, kind, url + level for shares) and merges `/me/shared`; new `search_apps` filters server-side (`?q=` on both routes). `get_app` unchanged.
- [x] Web UI (step 9) — commit c19e498: catalog folder grid + breadcrumbs, drag-and-drop and Move-menu filing (path-labelled targets), New folder, share dialog (user/workspace/group/public, single operate level, access preview, revoke), Shared with me page and sidebar entry, Workspace → General sharing toggle. Shared-only principals get the shared apps in the shell instead of the 404 catalog. `npm run typecheck` and `npm run lint` clean.

## Decisions / deviations so far
- Claude Code workers CANNOT run in this container: 2GB cgroup limit, gateway alone ~1.7GB, swap full, 19 oom_kills — the Run A worker was SIGKILLed before committing (this also explains the previous dead attempt). Implementing inline; AGENTS.md deviation reported.
- Public folder/app shares are gated by the same workspace `sharing_enabled` setting; there is no separate workspace-level public-links setting in the codebase (only per-app app_audience.public_enabled). Noted as spec deviation.
- A1 granter bound: phase 1 has a single 'operate' level and granting requires apps:update, so the bound holds by construction; helper comment marks the phase-2 obligation (shortcut comment in folders.go createFolderShare).
- shareMatchSQL uses a recursive subtree CTE correlated on the share row — verified executes on PG18; SharesForUser uses an uncorrelated fold(id,root) CTE for portability.
- [x] Folders CRUD + move + shares (Go)
- [x] appAccess unification + A9
- [x] MCP compact list_apps + search_apps
- [x] Web UI
- [x] Tests + verification

## A9 app-RLS audit (step C)

Scope: every RLS predicate that could key on workspace membership, run after `b349ca9`
set `current_user_kind() = 'shared'` for non-member share recipients.

- The runtime exposes only `meadow.user_id`, `meadow.user_email`, `meadow.groups`,
  `meadow.user_kind`, `meadow.link_token_hash` (runtime.go:180-184). There is **no**
  workspace-id GUC and no `current_workspace()` helper, so an app RLS predicate
  cannot directly ask "is this user a member of the workspace".
- `has_group('slug')` reads `meadow.groups`, which LoadIdentityForUser populates
  **only for the operating workspace** and only from `group_members`. A shared
  non-member has no membership row there, so group predicates cannot admit them.
  Cross-workspace group shares are rejected at grant time.
- `meadow_users` (plan.go:112) is `users ⋈ workspace_members` filtered to the app
  workspace. A shared recipient gets **no row** — blank owner-name joins (the
  §8f concern) but no access. It is a view, not an RLS predicate.
- Repo manifests audit (`internal/server/testdata/*`, `apps/plans`, seed):
  predicates use `current_user_kind() = 'internal'` together with
  `current_user_id()` ownership or `has_group`. Shared kind fails every `internal`
  test; no predicate is phrased as bare "member of this workspace". No predicate
  was weakened.
- `identityMaySelectInsertedRows` (rls_kind.go) treats `shared` like any other
  non-internal kind: `RETURNING *` is skipped when the select predicate names
  `internal`, so a shared insert cannot read back rows RLS hides. Added a `shared`
  case to `TestRlsSelectAllowsKind`.
- Residual risk (documented, not fixed): apps that deliberately publish
  `select: "true"` are readable by any principal that can operate them, which is
  the intended operate model bounded by app RLS. Apps that want stronger isolation
  must key their predicates on `current_user_id()`/groups, as the fixtures do.

## Deviations / decisions in this pass

- Shared-principal management verbs return **404**, not 403: the exact-path
  allowlist (§8g-1) hides every route not needed for operate. Workspace members
  without the verb still get 403 from RBAC. This resolves the tension between the
  §8 test wording ("management 403") and §8g-1 ("all else 404") in favour of the
  stricter, non-disclosing 404 for outsiders.
- `/me/shared` gained `color`, `version`, `folder_id`, `folder_path` so the shell
  can render a shared app without fetching the home workspace's manifest/catalog.
  Still no members, settings or other apps (A5 test updated).
- `GET {ws}` is allowlisted for a shared principal but returns a stripped view
  (zero counts, empty perms). The shell needs the workspace name/slug; catalog,
  layout, settings, roles and audit stay 404.
- Workspace-wide epoch means a share change also invalidates ordinary members'
  app tokens/signed URLs. They are 5–10 minute artefacts and the shell re-mints
  them, so this is accepted in exchange for immediate revocation. Pre-epoch
  tokens (epoch 0) remain valid only while `shares_epoch` is still 0.


FOUNDER DECISION 2026-11-06 09:22 (§11 Q1 resolved): stay with FOLDERS-AS-ORGANIZATION for phase 1 — workspace roles still see all their apps; folder membership never revokes app access. Drive-like ACL revisit deferred to phase 2. No access-narrowing logic is shipped; the isolated hook stays unused. Confirmed by All Bru in Telegram topic 2 ("Sure" answering Turtule's keep-organization recommendation).

## Continuation check 2026-11-06 (this worktree)

- Expected start HEAD 081e2e5, actual HEAD e2b4ef0. `git merge-base --is-ancestor 081e2e5 HEAD` confirms e2b4ef0 is a **descendant** (the pushed MCP step-D commit: flat folder listing + workspace-scoped MCP shares). No divergent/foreign state; origin/folders/phase1 == e2b4ef0. Proceeding from e2b4ef0 rather than restarting.
- Untracked WIP is step E (web catalog folders/shared page) plus README/SKILL docs; the notes' old "UNCOMMITTED Go/MCP" description predates e2b4ef0.

## Continuation 2026-11-06 (post-f4a0f9d, qwen lane)

- Verified start HEAD `e2b4ef0` (descendant of the brief's `f4a0f9d`; origin/folders/phase1 matched). Steps A–D were already committed, so nothing was restarted.
- Finished the uncommitted step E web WIP instead of rewriting it: added path-labelled move targets (drag & drop already existed), a Workspace → General "Cross-workspace sharing" toggle backed by `GET/PUT /sharing-settings` (shares stay off until an admin opts in), and kept the catalog as folders-as-organization (no access narrowing).
- Untracked `FOLDERS_DESIGN_REVIEW.md` and `WORKER_PROMPT.md` are inputs/local briefs, not shipped code; leave them out of the commits.

### Verification gates (verbatim tails)

```
$ export PATH=/home/node/.local/go/bin:$PATH; export CGO_ENABLED=1; export CC="zig cc -target x86_64-linux-gnu"
$ go build ./...
BUILD_OK
$ go vet ./...
VET_OK
```

```
$ MEADOW_TEST_DATABASE_URL=postgres://postgres@127.0.0.1:18432/postgres?sslmode=disable go test ./...
--- FAIL: TestContentOrigin (2.01s)
    server_test.go:447: import map should version toolchain URLs: <!doctype html>
FAIL
FAIL	github.com/meadow-platform/meadow/internal/server	292.893s
--- FAIL: TestSnapshotDBForceRLSFullDump (1.14s)
    snapshot_test.go:93: database backup failed before update
FAIL
FAIL	github.com/meadow-platform/meadow/internal/updater	3.636s
```

Only the two documented pre-existing failures; every other package is `ok`, including `internal/mcpserver`, `internal/core`, `internal/auth`, `internal/manifest` and the folders/sharing route + security tests. Test Postgres (18.6, port 18432) was reachable, so migration 0038 and all DB-backed tests ran; schema was not touched in this pass.

```
$ cd web && npm run typecheck
TYPECHECK_EXIT=0
$ npm run lint
✖ 2 problems (0 errors, 2 warnings)   # pre-existing settings.tsx / secrets.tsx deps warnings
LINT_EXIT=0
```

`vite build` was deliberately not run (container memory ceiling; per the brief).

## Completions checklist

- [x] A — appAccess unification + shared principal. Single `internal/server/access.go:appAccess` used by routes, runtime and audience; shares never enter `c.Perms`; exact-path allowlist (`GET {ws}`, token, queries, actions) with 404 elsewhere. Evidence: `TestSharedPrincipalRouteAllowlist`, `TestFolderRoutesPerms` pass.
- [x] B — revocation within one request. `AppClaims.Epoch` vs `workspaces.shares_epoch` on app JWTs and signed delivery/file URLs; revoke/member removal bump the epoch. Evidence: `TestShareRevocationNextRequest` passes; core tests green.
- [x] C — A9 audit. Findings in the "A9 app-RLS audit" section above: no workspace-id GUC, group/member predicates cannot admit `shared`, no predicate weakened, `shared` added to `TestRlsSelectAllowsKind`.
- [x] D — MCP compact `list_apps` + `search_apps` (commit e2b4ef0). Compact fields incl. `folder_path`, `shared_from`, `level`; merges `/me/shared`; server-side `?q=`; `get_app` unchanged. Evidence: `internal/mcpserver` ok, `TestMcpToolSurface`/remote tests pass.
- [x] E — Web UI (commit c19e498). Catalog folder grid + breadcrumbs, drag & drop / Move menu, New folder; share dialog (user/workspace/group/public, operate only, access preview, revoke); Shared with me page + sidebar; sharing opt-in toggle. Typecheck/lint clean.
- [x] F — Verification. Go build/vet clean; go test only the two documented pre-existing failures; web typecheck/lint clean; §8 tests present and passing; no schema change this pass.
