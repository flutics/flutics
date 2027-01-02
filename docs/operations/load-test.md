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
| Realtime SSE clients | `loadtest/scripts/realtime-clients.mjs` — parallel streams (k6 has no SSE); fixture app `loadtest/fixtures/rt-ping` |
| Run both sizes | `loadtest/scripts/run-all.sh` |
| Run one size | `loadtest/scripts/run-benchmark.sh small\|large` (`RT_CONNECTIONS=0` default; set `RT_CONNECTIONS` to run SSE clients beside k6) |
| Native ~60s mixes | `loadtest/scripts/run-native.sh` (no Docker; see [Native realtime checks](#native-realtime-checks)) |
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

### Realtime streams

`POST /api/v1/w/{ws}/apps/{slug}/realtime` is server-sent events. Limits (per instance): **10** open streams per user, **200** per org, **1000** total — excess returns **429** `too many open realtime streams` (not counted as a harness failure).

`realtime-clients.mjs` logs in as load-test users, opens `RT_CONNECTIONS` streams (default **0**, ramped over `RT_RAMP_SECONDS`), subscribes to `rt-ping` / channel `ping`, issues `ping` actions for delay measurement, and reports open latency and event delay percentiles. With Docker, `run-benchmark.sh` starts it when `RT_CONNECTIONS` ≠ 0 (default **0**).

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

`contacts_list` in the Business Suite counts companies per row; flutics-apps now has an index for it, see [before and after](#contacts_list-before-and-after-its-index).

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

## Native realtime checks

These numbers are **not comparable** to the Docker results above: 25 users for 60 s, a server built from source on 2 CPUs (`FLUTICS_CPUSET=0,1`) with a soft memory limit (`GOMEMLIMIT=1500MiB`) and a throwaway Postgres without a CPU cap. k6 and the realtime clients share the same host.

```bash
FLUTICS_APPS_DIR=/path/to/flutics-apps loadtest/scripts/run-native.sh 0 0 100 200
```

Each argument is one 60 s run with that many realtime streams. Percentiles leave out the first 15 s, when all 25 users sign in at once.

### Results (2027-01-01, after v1.17.1)

| Streams | Requests/s | Errors | `contacts_list` p50 / p95 | Stream open p95 | Event delay p50 / p95 |
|---|---|---|---|---|---|
| 0 (run 1) | 64.6 | 0 | 266 / 786 ms | | |
| 0 (run 2) | 74.7 | 0 | 253 / 487 ms | | |
| 100 | 64.4 | 0 | 257 / 505 ms | 308 ms | 199 / 319 ms |
| 200 | 70.0 | 0 | 224 / 509 ms | 225 ms | 282 / 442 ms |

- All 100 and 200 streams opened, and none dropped early. The spread between the two runs without streams is larger than any effect of the streams.
- 15 s after the streams closed, the server was back at 29 open files and 22 database connections, the same as without streams, and one user could open 10 new streams (the per-user limit).
- Server memory after each run was 497, 689, 762 and 1051 MiB. It also rose between the runs without streams, so these short runs do not separate streams from other load. The cause was a leak, fixed after v1.17.1: see [Soak results](#soak-results).

### `contacts_list` before and after its index

[flutics-apps#221](https://github.com/flutics/flutics-apps/pull/221) added an index for the company count per contact. Two runs each, no streams:

| Apps | p50 | p95 |
|---|---|---|
| Before | 267 / 240 ms | 499 / 401 ms |
| After | 266 / 253 ms | 786 / 487 ms |

With the 600 contacts per organization seeded here the index makes no measurable difference. It matters for larger tables: with 20,000 contacts and 60,000 links a page of 100 went from 1795 ms to 69 ms.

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

## Memory soak (native)

Steady load for **60+ minutes** with **100** realtime streams held open (reconnecting before the **5 minute** app token expires). k6 uses the same 25-user minute profile for the full window; soak mode does **not** write per-request k6 JSON.

Builds `cmd/flutics-server` with `-tags loadtest` only for this harness: loopback `net/http/pprof` and `/loadtest/stats` when `FLUTICS_LOADTEST_PPROF` is set (not present in normal release binaries). Profiles: heap after GC at warmup (~5 minutes, or one tenth of the run if shorter) and at the end while k6 and streams still run, plus `heap-diff-top.txt` from `go tool pprof -top -diff_base`.

Once per minute while the soak runs, `soak.csv` in the run dir gets one line: elapsed seconds, `VmRSS` and `RssAnon` in **KiB** (the `_kb` columns), `heap_inuse_bytes` and `heap_live_gc_bytes` in **bytes**, goroutines, open file descriptors, Postgres backends (empty fields when a value is unavailable). Heap columns come from `GET /loadtest/stats`, which runs a full garbage collection on each request so the live-heap number is comparable minute to minute. One last line is written after the load has stopped.

When `RT_SECONDS` is longer than four minutes (also with `run-benchmark.sh`), each stream reconnects shortly before its five-minute app token expires (`RT_TOKEN_REFRESH_SEC`, default 240).

```bash
export K6_BIN=/path/to/k6
export FLUTICS_APPS_DIR=/path/to/flutics-apps
mkdir -p /tmp/flutics-soak && LOADTEST_RUN_DIR=/tmp/flutics-soak \
  SOAK_MINUTES=65 ./loadtest/scripts/run-native.sh 100
```

### Soak results

65 minutes on 2027-01-02 with the v1.18.0 code: 25 k6 users, 100 streams, server limited to 2 CPUs and `GOMEMLIMIT=1500MiB`. The first five minutes are warm-up and left out.

| Minutes | Live heap after GC, median (min to max) | RSS, median (max) |
|---|---|---|
| 5 to 20 | 62 MiB (39 to 177) | 228 MiB (323) |
| 20 to 35 | 64 MiB (47 to 145) | 207 MiB (293) |
| 35 to 50 | 67 MiB (50 to 128) | 203 MiB (285) |
| 50 to 65 | 62 MiB (35 to 130) | 189 MiB (261) |

- **No leak in this run.** The heap profile at the end was 3 MiB larger than the one after warm-up. Goroutines (about 290), open files (160) and database connections (22 to 23) stayed level.
- **The growth seen in v1.17.1 was a leak.** The server kept one parsed manifest per app in use every 30 seconds. [#280](https://github.com/flutics/flutics/pull/280) fixed it in v1.18.0. In a 7-minute run with 20 streams, live heap went from 216 MiB in the first minute to 463 MiB in the last before the fix, and from 72 to 42 MiB after it.
- **Requests:** 360,598 at 92 per second, p50 216 ms, p95 509 ms. All 100 streams opened and none dropped early. Event delay was 210 ms p50 and 552 ms p95.
- **Nine sign-ins got a 503.** All 25 users signed in at the same moment when the load started. Password checks run at most four at a time here, and a request that waits longer than 3 seconds is told to try again. No other request failed.

## Follow-ups

- Measure lists with larger tables (this seed has 600 contacts per organization).
- Optional: Prometheus export for k6; keep large `results-*.json` out of git (see `loadtest/.gitignore`).
