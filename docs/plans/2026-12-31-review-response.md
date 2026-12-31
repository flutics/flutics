# Response to the independent review (31 December 2026)

Checked: flutics 3028d28, flutics-apps 967f584, flutics-site 166c799 and the
hosted control plane. Approved on 31 December 2026; steps 1 to 6 are in progress.

This is the public version. Reproduction details for problems that are still open
are left out until their fix ships, and will be described in the release notes.

Sizes: S = under about 100 changed lines, M = one normal PR, L = several PRs.

## Verdicts

| # | Item | Verdict | Action |
| --- | --- | --- | --- |
| 1 | Publish-time SQL runs with the server's database rights | Real, critical | Step 2 (gate), step 6 (containment) |
| 2 | Docs recommend a superuser | Real | Step 4 |
| 3 | Documented CI checks do not exist | Real: removed on purpose in 35c8356 | Step 1: delete the claims |
| 4 | False claims on the site | Real | Step 1 |
| 5 | Shared data has no per-user warning | Partly real: the exporter's RLS still applies per user (`internal/core/sharing_test.go:79`) | Step 3: document the rule |
| 6 | SQL function blocklist | Real | Step 3 |
| 7 | Web advisories | Real, low reachability | Step 4 |
| 8 | No SECURITY.md or external test | Real | Step 4; the test is step 8 |
| 9 | Functions without `search_path` | Real, low: two of 231 | Step 5 |
| 10 | Telemetry rate limit | Real, low | Step 4 |
| 11 | Contact form rate limit | Real, low | Step 1: small limit in code |
| 12.1 | Transactions cannot record the actor | Real | Step 3 |
| 12.2 | npm server has no web interface | Real, documented | None |
| 12.3 | SDK types not on npm | Real | None until an outside author needs them |
| 12.4 | Telemetry on by default, not stated | Already fixed: `internal/telemetry/telemetry.go:261` | None |
| 12.5 | Separate content domain not prominent | Already fixed: `docs/hosting/README.md:54` | None |
| 13 | No load or restore evidence | Real | Step 7 |
| 14 | Reposition the product | Opinion | None: the goal stays a sellable CRM/ERP suite |

The checks also found three problems the review missed. They are fixed in steps 3,
5 and 6.

## Item 1: design

### Phase A, the gate (step 2)

One check in `core.Publish`. A manifest with `hooks`, `migrate` or `post_migrate`
publishes only if one of these is true:

1. **Signed bundle.** Its manifest and bundle carry a valid marketplace signature.
2. **Self-hosted, explicit.** The actor is an instance administrator and passes
   `allow_raw_sql` (CLI: `--allow-raw-sql`). MCP and repository deploys never can.

In cell mode only the first applies. Everything else gets a 403 naming the field.
The `app.publish` audit entry records the SQL's hash. A dry run stays open to
Builders, since it runs no SQL.

The marketplace accepts these fields only from the official publisher, and hosted
installs send the signature. That part ships before the core gate, so suite
installs keep working.

### Phase B, containment (step 6)

| Option | For | Against |
| --- | --- | --- |
| A. Gate only | Small | Official apps and approved SQL still run with full server rights |
| B. Per-app owner role, separate login (the review's idea) | Strong boundary at publish | Publish stops being all-or-nothing; one credential per app |
| C. **Per-app owner role, `SECURITY DEFINER` runner** | Same transaction and connection; no new credentials; Postgres refuses role changes inside | Ownership change on upgrade |
| D. Allowlisted DDL | Looks simple | Function bodies are opaque text; false security and a lot of code |
| E. Human review of privileged functions | No code | Does not scale; protects nothing by itself |

**Choice: the gate, then C.**

- Each app gets a `NOLOGIN` owner role that owns its tables, sequences and
  functions. The server keeps the schema.
- Hooks and generated DDL on app tables run through a small `SECURITY DEFINER`
  function owned by that role, inside the publish transaction.
- After hooks, publish checks the functions the app created and fails if one is
  not contained.
- The first publish after the change reassigns existing objects in one
  transaction. It rewrites no data but takes short exclusive locks.
- Proof: install all 12 official apps fresh, and upgrade each from its previous
  version. Run the full database suites.

## Work plan, in order

| Order | Work | Items | Repo | Size | Risk |
| --- | --- | --- | --- | --- | --- |
| 1 | Remove false claims; fix captions and images; add limits | 3, 4, 11 | flutics, flutics-site | S | Low |
| 2 (first) | Raw SQL gate, hosted part then core | 1 | hosted, flutics, flutics-apps | M | Medium: wrong order breaks suite installs |
| 3 | Query checks; `$user_id` in transactions | 6, 12.1 | flutics | S | Low |
| 4 | Non-superuser setup, SECURITY.md, client IP, dependencies | 2, 7, 8, 10 | flutics, hosted | M | Low to medium: React Router major |
| 5 | Inventory helpers called by other apps | 9 | flutics-apps | M | Medium: touches stock posting |
| 6 | Per-app owner role and runner | 1 | flutics, flutics-apps | L | High |
| 7 | One timed restore onto an empty machine, published | 13 | flutics | S | None |
| 8 | External penetration test | 8 | outside | n/a | Cost |

## Not doing

- New CI workflows, link-check tests or a `search_path` lint.
- Bundling the web interface in the npm server: Docker already covers it.
- A load test, until a pilot customer gives us a realistic target.
- A site rewrite around "internal apps platform".
