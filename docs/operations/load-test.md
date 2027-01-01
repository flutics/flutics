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
| Run both sizes | `loadtest/scripts/run-all.sh` |
| Run one size | `loadtest/scripts/run-benchmark.sh small\|large` |
| Summarize JSON | `loadtest/scripts/analyze-k6.mjs` |

Build the server image from repo root (`Dockerfile`). On a clean VM:

```bash
# needs docker, go, node, python3 and k6
git clone https://github.com/flutics/flutics-apps /tmp/flutics-apps   # or set FLUTICS_APPS_DIR
./loadtest/scripts/run-all.sh
```

**Secrets.** User passwords are **not** committed. `provision.sh` uses `LOADTEST_PASSWORD` when set, otherwise reuses `loadtest/.loadtest-password` if present, otherwise generates `lt-<random>` and writes that file (gitignored). Benchmarks read the password via `loadtest/scripts/load-password.sh` (env or file).

**App install in cell mode.** Business Suite apps contain publish-time SQL, so the harness uses the **supported marketplace path**: a local mock of `GET /marketplace/v1/keys` (`loadtest/tools/mp-keys-server`) and **`publish-signed`** (`marketplace_kid` + `marketplace_signature` on multipart publish). No raw-SQL bypass flags.

**Note:** API uses `network_mode: host` (Postgres stays on the published Docker port). the limits on `api` still apply, and it listens on `127.0.0.1` only.

## Workload model

- **5 orgs** (`org1`–`org5.cells.test`), each with **4** workspace users (`orgN-user1`…`4`) in groups `sales`, `warehouse`, `finance` with the **Member** role bound to those groups (required for app API access).
- Per-iteration mix (after one login per virtual user): `me`, workspaces, six list queries (contacts/accounts/orders/products/stock/invoices), occasional detail, ~8% `save_contact`, ~3% MCP `tools/list` (requires `Accept: application/json, text/event-stream`).
- Ramp scenario: 0 → **125** VUs over ~8.5 minutes (`k6/scenario.js`).

Seed scale (per org, after provision): on the order of **hundreds** of contacts/accounts/products and **100+** orders (see `seed-bulk.mjs`).

## Results (2027-01-01, Flutics **v1.17.1**, one VM)

Shedding uses **75% / 82% / 90%** of the cgroup cap with **file cache excluded** from pressure (see [CPU / memory](#cpu--memory)). `run-benchmark.sh` prints cgroup limits before k6 and **`oom=false`** on the API container after each run.

### Summary table

| API limits | Steady capacity (p95 &lt; 500 ms, 30 s windows) | Steady capacity (p95 &lt; 1 s) | At max ramp (125 VU target) | Stability (OOM) |
|------------|--------------------------------------------------|--------------------------------|-----------------------------|-----------------|
| **0.5 vCPU, 1 GiB** | **~51.3 req/s**, **~11 VUs** (p95 ~345 ms) | **~57.5 req/s**, **~24 VUs** (p95 ~592 ms) | **~28%** HTTP failures overall; shedding from ~**24 VUs** upward (503s); lists **p95 ~2.5 s** on surviving requests at high VU | **No OOM** — peak RSS **~742 MiB / 1 GiB**, `oom=false` |
| **1 vCPU, 2 GiB** | **~60.3 req/s**, **~17 VUs** (p95 ~335 ms) | same band through **~67 VUs** (p95 &lt; 1 s) | **~39%** HTTP failures at top ramp; lists **p95 ~1.6–1.7 s** on surviving requests | **No OOM** — peak RSS **~1.06 GiB / 2 GiB**, `oom=false` |

`run-benchmark.sh` stops when the API container has no memory or CPU limit, and prints the limits it found.

### Slowest endpoints (whole ramp, successful requests)

| Size | Tag | p95 (typical) |
|------|-----|----------------|
| Small (1 GiB) | `login`, six list queries | **~2.4–2.7 s** |
| Large (2 GiB) | list queries, `mcp_tools_list` | **~1.6–1.9 s** |

Full windowed breakdown: `loadtest/results-small-analysis.txt` and `loadtest/results-large-analysis.txt`.

Likely cause in Business Suite manifests: `contacts_list` uses a per-row `count(*)` subquery (`companies_count`); fix belongs in **flutics-apps**, not core.

### CPU / memory

When the container has a memory cap, the server adapts to it. File cache does not count as used memory, because the kernel drops it before it kills anything.

| Share of the cap | What happens |
|------------------|--------------|
| 75% | Go's memory limit (`GOMEMLIMIT`): garbage collection works harder. Set `GOMEMLIMIT` yourself to override it. |
| 82% | At most 48 requests run at once; more get `503 overloaded` with `Retry-After: 2`. Open realtime streams do not count. |
| 90% | Every request gets `503 overloaded`, except `/healthz`, `/readyz` and `/metrics`. The server hands unused memory back to the system. |

### Postgres pool (`FLUTICS_DB_MAX_CONNS=20`)

Typical post-run snapshot: **21** backends (`active` 1 + `idle` 20).

### MCP

With session cookies, `tools/list` succeeds when k6 sends `Accept: application/json, text/event-stream`. Under heavy shedding, MCP checks fail with the same 503/timeouts as other routes.

## Recommended sizing (shared cell)

| Cell API size | Orgs per cell | End-user accounts (Member) | Concurrent interactive users | Notes |
|---------------|---------------|----------------------------|------------------------------|-------|
| 0.5 vCPU, 1 GiB | **≤ 3** | ≤ 12 (4 per org) | **~15–20** at p95 &lt; 1 s | Expect **503 shedding** above ~25 VUs in a multi-org ramp |
| 1 vCPU, 2 GiB | **5** (tested) | **20** (4 × 5 orgs) | **~15–20** at p95 &lt; 500 ms | **~60 req/s** in the healthy band |

## What the server and tools gained (v1.17.1)

1. **Load harness:** Docker compose, k6 scenario, provision, marketplace-signed publish tools, analysis script.
2. **Provision RBAC:** **Owner** on org admin for publish; **Member** role bindings on workspace groups (`fix-groups.sh` / `provision.sh`).
3. **Server:** memory limits from the container's cap (above), agent tool-list cache cap (256 entries).
4. **Go client library:** optional `marketplace_kid` / `marketplace_signature` on publish, used by `publish-signed` (the CLI has no flag for it).
5. **k6:** per-VU sessions, MCP `Accept` header.

## Follow-ups

- Reduce list-query latency in **flutics-apps** (e.g. `contacts_list` correlated subquery).
- Optional: Prometheus export for k6; keep large `results-*.json` out of git (see `loadtest/.gitignore`).
