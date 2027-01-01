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
# needs docker, go, node, python3 and k6
git clone https://github.com/flutics/flutics-apps /tmp/flutics-apps   # or set FLUTICS_APPS_DIR
./loadtest/scripts/run-benchmark.sh small   # starts the stack, provisions it (long), then runs k6
./loadtest/scripts/run-benchmark.sh large --no-provision
```

**Secrets.** User passwords are **not** committed. `provision.sh` uses `LOADTEST_PASSWORD` when set, otherwise reuses `loadtest/.loadtest-password` if present, otherwise generates `lt-<random>` and writes that file (gitignored). Benchmarks read the password via `loadtest/scripts/load-password.sh` (env or file).

**App install in cell mode.** Business Suite apps contain publish-time SQL, so the harness uses the **supported marketplace path**: a local mock of `GET /marketplace/v1/keys` (`loadtest/tools/mp-keys-server`) and **`publish-signed`** (`marketplace_kid` + `marketplace_signature` on multipart publish). No raw-SQL bypass flags.

**Note:** API uses `network_mode: host` (Postgres stays on the published Docker port). the limits on `api` still apply, and it listens on `127.0.0.1` only.

## Workload model

- **5 orgs** (`org1`–`org5.cells.test`), each with **4** workspace users (`orgN-user1`…`4`) in groups `sales`, `warehouse`, `finance` with the **Member** role bound to those groups (required for app API access).
- Per-iteration mix (after one login per virtual user): `me`, workspaces, six list queries (contacts/accounts/orders/products/stock/invoices), occasional detail, ~8% `save_contact`, ~3% MCP `tools/list` (requires `Accept: application/json, text/event-stream`).
- Ramp scenario: 0 → **125** VUs over ~8.5 minutes (`k6/scenario.js`).

Seed scale (per org, after provision): on the order of **hundreds** of contacts/accounts/products and **100+** orders (see `seed-bulk.mjs`).

## Results (2027-01-01, one VM)

These runs used earlier limits: `GOMEMLIMIT` at 85% of the cap and 503s from 82%, with file cache counted as used memory. The limits changed afterwards (see [CPU / memory](#cpu--memory)), so the failure rates above ~90 VUs need a new run. The throughput numbers in the healthy range do not depend on them.

### Summary table

| API limits | Steady capacity (p95 &lt; 500 ms, 30 s windows) | Steady capacity (p95 &lt; 1 s) | At max ramp (125 VU target) | Stability |
|------------|--------------------------------------------------|--------------------------------|-----------------------------|-----------|
| **0.5 vCPU, 1 GiB** | **~45 HTTP req/s**, **~11 VUs** (p95 ~465 ms) | same as left column | Above ~90 VUs: **~80% HTTP failures** (mostly **503 overloaded**); container **stays up** (no cgroup OOM / exit 137) with `GOMEMLIMIT` + shedding | Healthy band **~10–15** concurrent users; shedding instead of OOM above that |
| **1 vCPU, 2 GiB** | **~48.3 HTTP req/s**, **~13 VUs** (p95 ~490 ms) | **~48.6 req/s**, **~20 VUs** (p95 ~661 ms) | Lists **p95 ~2.4–3.7 s** at high VU, then mostly 503s above ~110 VUs | Peak RSS **~1.3 GiB / 2 GiB** |

`run-benchmark.sh` stops when the API container has no memory or CPU limit, and prints the limits it found.

### Slowest endpoints (large cell, whole ramp)

| Tag | p95 (typical) |
|-----|----------------|
| `contacts_list` | 12.7 s |
| `accounts_list` | 5.1 s |
| `invoices_list`, `stock_list`, `products_list`, `orders_list` | 3.3–4.2 s |

Full numbers: `loadtest/results-large-analysis.txt` and `loadtest/results-small-analysis.txt`.

Likely cause in Business Suite manifests: `contacts_list` uses a per-row `count(*)` subquery (`companies_count`); fix belongs in **flutics-apps**, not core.

### CPU / memory

When the container has a memory cap, the server adapts to it. File cache does not count as used memory, because the kernel drops it before it kills anything.

| Share of the cap | What happens |
|------------------|--------------|
| 75% | Go's memory limit (`GOMEMLIMIT`): garbage collection works harder. Set `GOMEMLIMIT` yourself to override it. |
| 82% | At most 48 requests run at once; more get `503 overloaded` with `Retry-After: 2`. Open realtime streams do not count. |
| 90% | Every request gets `503 overloaded`, except `/healthz`, `/readyz` and `/metrics`. The server hands unused memory back to the system. |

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

## What the server and tools gained

1. **Load harness:** Docker compose, k6 scenario, provision, marketplace-signed publish tools, analysis script.
2. **Provision RBAC:** **Member** role bindings on workspace groups (`fix-groups.sh` / `provision.sh`).
3. **Server:** memory limits from the container's cap (above), agent tool-list cache cap (256 entries).
4. **Go client library:** optional `marketplace_kid` / `marketplace_signature` on publish, used by `publish-signed` (the CLI has no flag for it).
5. **k6:** per-VU sessions, MCP `Accept` header.

## Follow-ups

- Reduce list-query latency in **flutics-apps** (e.g. `contacts_list` correlated subquery).
- Run both sizes again with the current memory limits.
- Optional: Prometheus export for k6; keep large `results-*.json` out of git (see `loadtest/.gitignore`).
