# Response to the independent review (31 December 2026)

Checked: flutics 3028d28, flutics-apps 967f584, flutics-site 166c799 and the
hosted control plane. Approved on 31 December 2026; steps 1 to 6 are in progress.

This is the public version. Details of problems that are still open are left out
until their fix ships.

Sizes: S = under about 100 changed lines, M = one normal PR, L = several PRs.

## Verdicts

Thirteen of the 14 items were confirmed in full or in part. Two sub-items were
already fixed (`internal/telemetry/telemetry.go:261`, `docs/hosting/README.md:54`),
and item 14, repositioning the product, is an owner decision: **internal apps
first**, with the Business Suite as a reference app set, not the sole product
goal. The checks also found three problems the review missed.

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

### Phase B (step 6)

A second layer behind the gate, described in the release that ships it.

## Work plan, in order

| Order | Work | Repo | Size |
| --- | --- | --- | --- |
| 1 | Correct the docs and the site | flutics, flutics-site | S |
| 2 (first) | Raw SQL gate, hosted part then core | hosted, flutics, flutics-apps | M |
| 3 | Manifest query and transaction checks | flutics | S |
| 4 | Database setup, SECURITY.md, dependencies | flutics, hosted | M |
| 5 | Stock posting between apps | flutics-apps | M |
| 6 | Second layer for publish-time SQL | flutics, flutics-apps | L |
| 7 | One timed restore onto an empty machine, published | flutics | S |
| 8 | External penetration test | outside | n/a |

## Decisions

| Date | Decision |
| --- | --- |
| 2027-01-01 | Product positioning leads with **governed internal apps**; the Business Suite in flutics-apps is a reference install, not the primary pitch. |

## Not doing

- New CI workflow files or link-check tests. Scans run as steps in the existing ones.
- Bundling the web interface in the npm server: Docker already covers it.
- A separate load test before using the one already documented in
  [`docs/operations/load-test.md`](../operations/load-test.md).