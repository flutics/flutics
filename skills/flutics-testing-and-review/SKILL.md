---
name: flutics-testing-and-review
description: 'Test and review Flutics changes and apps: Go unit/integration tests, web unit checks, Playwright E2E at 1280x800 and 390x844, tenant isolation and security checklist, and lean PR hygiene. Use before claiming a change is done.'
---

# Flutics testing and review

Verify observable behavior, not internals or "it compiles". Run the relevant checks, inspect the diff, and report anything skipped or still unverified.

## Go and web checks

```bash
go build ./... && go vet ./...
sh scripts/testpg-up.sh && sh scripts/test-db.sh   # DB tests skip under plain go test
(cd web && npm ci && npm run build)
(cd web && npm run check:frontend)   # typecheck + lint
(cd web && npm run test:api)         # other scripts: test:settings-registry, test:navclick, ...
```

- Go DB tests need the shared test Postgres: run them through `scripts/test-db.sh` (it sets `FLUTICS_TEST_PG_URL`, `FLUTICS_TEST_PG_TEMPLATE` and `FLUTICS_TEST_DATABASE_URL`; CI does the same). Each test creates/drops a database from a migrated template. Tests **skip** when Postgres is unreachable — confirm output says `ok`, not skipped. Migration changes also run `scripts/test-migrations-postgres.sh`.
- Web unit tests use `node --test --experimental-strip-types src/<name>.test.ts` (or an `npm run test:<name>` script); `npm run test:bundle-no-eval` guards the app bundle.
- For a package under `web/`, run `npm run build` as well as typecheck/lint. `apps/plans` changes need `python3 apps/plans/scripts/build-content.py` and `build-content.py --check` (CI checks generated `apps/plans/src/content.ts`).
- App changes: validate the manifest (`flutics validate`), dry-run publish, and test the actual flow in the shell. Unit-test pure helpers; cover success, empty, loading, error and duplicate-submit paths.

## Playwright E2E

```bash
cd web && npx playwright install chromium   # once per machine
npm run test:e2e                            # config: web/playwright.config.ts
docker build -t flutics:pr2 . && scripts/e2e-docker.sh
FLUTICS_E2E_AIO=1 FLUTICS_E2E_IMAGE=flutics/flutics:<tag> scripts/e2e-docker.sh
```

- Playwright config: `testDir: ./e2e`, `baseURL: FLUTICS_E2E_URL ?? http://localhost:18080`, 45s timeout, serial (`fullyParallel: false`), no retries, trace on failure, screenshot on failure. Email/password come from `FLUTICS_E2E_EMAIL` / `FLUTICS_E2E_PASSWORD` (defaults in specs); Docker smoke env: `FLUTICS_E2E_IMAGE`, `FLUTICS_E2E_PORT`, `FLUTICS_E2E_CONTENT_PORT`, `FLUTICS_E2E_KEEP=1`.
- Every UI spec runs both viewports: **1280x800** and **390x844**. At each:
  - assert no horizontal overflow: `document.documentElement.scrollWidth <= document.documentElement.clientWidth + 1`;
  - fail on `pageerror`, unexpected console errors, and HTTP >= 400 responses (existing specs ignore favicon noise and the expected unauthenticated `/api/v1/me` 401);
  - use real sign-in and accessible locators (`getByRole`, `getByLabel`, `getByPlaceholder`), wait for visible state/`networkidle`, and check light and dark mode for visual changes.
- Existing patterns to copy: `web/e2e/shell.spec.ts` (shell routes, a11y, marketplace), `web/e2e/admin-workflows.spec.ts` (admin CRUD, role delete 409, audit/events empty states), `web/e2e/settings-account.spec.ts`, `web/e2e/smoke.spec.ts` (login + shell, no page/console errors).
- Add a screenshot under `docs/screenshots/` when a page is added or substantially changed. Marketing site capture: `cd web && npm run test:site`.

## Tenant isolation and security checklist

For app manifests and platform changes, verify both the allowed path and the denial path:

- **RLS and roles:** app SQL runs under the app's restricted Postgres role with per-request `flutics.*` identity (`SET LOCAL ROLE`, never the server role). Test two users and two workspaces: users cannot read or write other users' rows; a write refused by RLS returns 403 `forbidden`, a missing row 404 `not_found`; cross-app reads use only granted views. Do not build SQL from user input; use `:named` args.
- **RBAC and tokens:** every new endpoint declares and checks a workspace permission; add a test proving a non-admin is rejected. Workspace scoping and token scopes apply (service tokens have no user and cannot run app queries/actions; bound PATs cannot escape their workspace; agent scopes `agent:read`/`agent:write`/`agent:app:<slug>` and manifest/workspace agent switches are enforced). External users cannot use MCP or internal-only imports.
- **Secrets:** storage keys, SCIM tokens, webhook signing secrets, vault values and OAuth secrets are write-only: never returned by APIs, never logged, never in audit details, never in manifest files. Never disable TLS verification or auth to make something pass.
- **SQL and network:** app SQL guard rejects DDL/DML/multiple statements, schema-qualified names, locking clauses, and denied functions (e.g. `pg_*`, sequence functions, catalog/session introspection). Webhooks, SSO and Snowflake must block private/loopback/link-local addresses after DNS resolution unless explicitly allowlisted; webhook hosts obey the allowlist; signed-file downloads restrict `Content-Disposition` to attachment except safe media types and set `Content-Security-Policy: sandbox; default-src 'none'`.
- **Boundaries:** CSP/iframe sandbox and the separate content origin stay intact; app bundles have no arbitrary network access; uploads validate type/size; CSV export neutralizes formula cells (`=`, `+`, `-`, `@`); CSV import is internal-user-only, respects RLS/action rules, and caps body/batch size; CSRF and same-origin checks remain on state-changing browser routes.
- **Audit and deletion safety:** security-relevant actions write audit rows (`mcp.tool`, `agent.call`, `action.mutation` with column names only, `action.import_call`, `app.publish`, `app.delete`, auth events, etc.). Deleting an app imported by another app is refused (409); deleting a workspace/app preserves the expected safety checks; last active workspace Owner cannot be removed/demoted/suspended. For paginated/exported data, check page boundaries do not drop or duplicate rows.

## Review and lean PR hygiene

- Read the full diff and check for dead code, unused flags/fields, accidental generated files, secrets, and unrelated refactors. Prefer the smallest complete change; migrate callers before deleting old APIs.
- Keep docs current in the same commit: `README.md` (and subdirectory READMEs touched), `plans/` HTML (update `roadmap.html` Done/Next/Deferred + decision log, `plans/index.html` status, and any plan touched), `CHANGELOG.md` under `Unreleased`, and the matching skill under `skills/` when manifest/action/query/sharing/CLI/API behavior changes.
- Git: author `flutics <354431609+flutics@users.noreply.github.com>`; no co-author trailers; never `git commit --no-verify`. Run `make hooks` once per clone; the pre-commit hook checks staged `web/` paths and changed Go packages.
- Commit in small descriptive commits; PR title `type(scope): subject`; PR body <=40 lines with **Why**, **What changed**, **Scope**, **Verification** (commands actually run, results, and anything skipped).
- Product naming is **Flutics**; no personal names, personal domains, or legacy product names in public copy, seed data, fixtures or demos. UI copy is clean, antd defaults, no filler, both light and dark checked.
