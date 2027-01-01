# Shared-cell load test (Business Suite)

Capacity test for Flutics core running in **cell mode** with the Business Suite apps from [flutics-apps](https://github.com/flutics/flutics-apps) on `main`, mimicking several orgs on one API container (shared cell).

## Harness

| Piece | Location |
|--------|-----------|
| Compose stack | `loadtest/docker-compose.yml` |
| API size A (small cell) | `loadtest/compose.small.yml` — **0.5 CPU, 1 GiB** |
| API size B (large cell) | `loadtest/compose.large.yml` — **1 CPU, 2 GiB** |
| Postgres | **1 CPU, 1536 MiB**, `127.0.0.1:55432` (see compose `db` service) |
| Provision + seed | `loadtest/scripts/provision.sh` (5 orgs, marketplace-signed publish, bulk seed) |
| k6 scenario | `loadtest/k6/scenario.js` — session per VU, mixed read/write/MCP |
| Run one size | `loadtest/scripts/run-benchmark.sh small\|large` |
| Summarize JSON | `loadtest/scripts/analyze-k6.mjs` |

Build the server image from repo root (`Dockerfile`). On a clean VM:

```bash
./loadtest/scripts/gen-env.sh
sudo ./loadtest/scripts/hosts.sh
FLUTICS_DISABLE_RATE_LIMIT=1 ./loadtest/scripts/provision.sh   # once, long-running
./loadtest/scripts/run-benchmark.sh small
./loadtest/scripts/run-benchmark.sh large --no-provision
```

**Secrets.** User passwords are **not** committed. `provision.sh` uses `LOADTEST_PASSWORD` when set, otherwise reuses `loadtest/.loadtest-password` if present, otherwise generates `lt-<random>` and writes that file (gitignored). Benchmarks read the password via `loadtest/scripts/load-password.sh` (env or file).

**App install in cell mode.** Business Suite apps contain publish-time SQL, so the harness uses the **supported marketplace path**: a local mock of `GET /marketplace/v1/keys` (`loadtest/tools/mp-keys-server`) and **`publish-signed`** (`marketplace_kid` + `marketplace_signature` on multipart publish). No raw-SQL bypass flags.

**Note:** API uses `network_mode: host` (Postgres stays on the published Docker port). cgroup limits on `api` still apply.

## Workload model

- **5 orgs** (`org1`–`org5.cells.test`), each with **4** workspace users (`orgN-user1`…`4`) in groups `sales`, `warehouse`, `finance` with the **Member** role bound to those groups (required for app API access).
- Per-iteration mix (after one login per virtual user): `me`, workspaces, six list queries (contacts/accounts/orders/products/stock/invoices), occasional detail, ~8% `save_contact`, ~3% MCP `tools/list` (requires `Accept: application/json, text/event-stream`).
- Ramp scenario: 0 → **125** VUs over ~8.5 minutes (`k6/scenario.js`).

Seed scale (per org, after provision): on the order of **hundreds** of contacts/accounts/products and **100+** orders (see `seed-bulk.mjs`).

## Results (2027-01-01, this VM)

### Summary table

| API limits | Steady capacity (p95 &lt; 500 ms, 30 s windows) | Steady capacity (p95 &lt; 1 s) | At max ramp (125 VU target) | Stability |
|------------|--------------------------------------------------|--------------------------------|-----------------------------|-----------|
| **0.5 vCPU, 1 GiB** | **~45 HTTP req/s**, **~11 VUs** (p95 ~465 ms) | same as left column | Above ~90 VUs: **~80% HTTP failures** (mostly **503 overloaded**); container **stays up** (no cgroup OOM / exit 137) with `GOMEMLIMIT` + shedding | Healthy band **~10–15** concurrent users; shedding instead of OOM above that |
| **1 vCPU, 2 GiB** | **~48.3 HTTP req/s**, **~13 VUs** (p95 ~490 ms) | **~48.6 req/s**, **~20 VUs** (p95 ~661 ms) | Lists **p95 ~2.4–3.7 s** at high VU when limits are correct; failures rise if compose is still on 1 GiB | Peak RSS **~1.3 GiB / 2 GiB**; always verify `compose.large.yml` via `docker inspect` |

**Caveat:** Re-run `run-benchmark.sh` with `docker inspect` memory limit after each size; a recreate without `compose.large.yml` invalidates the large-cell row.

### Slowest endpoints (large cell, successful requests)

| Tag | p95 (typical) |
|-----|----------------|
| `orders_list`, `accounts_list`, `contacts_list` | ~2.4–2.5 s |
| `products_list`, `stock_list`, `invoices_list` | ~2.4 s |

Likely cause in Business Suite manifests: `contacts_list` uses a per-row `count(*)` subquery (`companies_count`); fix belongs in **flutics-apps**, not core.

### CPU / memory

- Server sets **`GOMEMLIMIT`** to ~**85%** of cgroup cap and returns **`503 overloaded`** when cgroup usage ≥ **~82%**, with a coarse in-flight cap under pressure.
- **Small cell:** RSS approaches **1 GiB**; shedding increases under ramp; older runs without shedding could **OOM (exit 137)**.

### Postgres pool (`FLUTICS_DB_MAX_CONNS=20`)

Typical post-run snapshot: **21** backends (`active` 1 + `idle` 20).

### MCP

With session cookies, `tools/list` succeeds when k6 sends `Accept: application/json, text/event-stream`. Failures under load are usually timeout/503 alongside other routes.

## Recommended sizing (shared cell)

| Cell API size | Orgs per cell | End-user accounts (Member) | Concurrent interactive users | Notes |
|---------------|---------------|----------------------------|------------------------------|-------|
| 0.5 vCPU, 1 GiB | **≤ 3** | ≤ 12 (4 per org) | **~10–15** | Expect **503 shedding** if many orgs ramp together |
| 1 vCPU, 2 GiB | **5** (tested) | **20** (4 × 5 orgs) | **15–20** at p95 &lt; 1 s (healthy window) | **~50 req/s** in the sub-500 ms band |

## Changes in this branch

1. **Load harness:** Docker compose, k6 scenario, provision, marketplace-signed publish tools, analysis script.
2. **Provision RBAC:** **Member** role bindings on workspace groups (`fix-groups.sh` / `provision.sh`).
3. **Server:** cgroup **`GOMEMLIMIT`**, memory-pressure **503** shedding, agent tool-list cache cap (256 entries).
4. **CLI:** optional `marketplace_kid` / `marketplace_signature` on publish multipart (for signing tools).
5. **k6:** per-VU sessions, MCP `Accept` header.

## Follow-ups

- Reduce list-query latency in **flutics-apps** (e.g. `contacts_list` correlated subquery).
- Tighten shedding thresholds vs observed **503** rates on 1 GiB at 125 VU ramp targets.
- Optional: Prometheus export for k6; keep large `results-*.json` out of git (see `loadtest/.gitignore`).