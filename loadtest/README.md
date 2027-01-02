# Shared-cell load test

See [docs/operations/load-test.md](../docs/operations/load-test.md) for methodology, resource limits, and results.

Quick start:

```bash
# needs docker, go, node, python3 and k6
git clone https://github.com/flutics/flutics-apps /tmp/flutics-apps   # or set FLUTICS_APPS_DIR
# optional: export LOADTEST_PASSWORD=...  (else provision generates one into .loadtest-password)
./scripts/run-benchmark.sh small   # starts the stack, provisions it, then runs k6
./scripts/run-benchmark.sh large --no-provision

# optional realtime SSE clients alongside k6 (k6 cannot open SSE)
RT_CONNECTIONS=100 ./scripts/run-benchmark.sh small --no-provision
```

Realtime clients: `scripts/realtime-clients.mjs` (`RT_CONNECTIONS`, `RT_SECONDS`, `RT_RAMP_SECONDS`). The harness publishes fixture app `fixtures/rt-ping` for ping events. Set `RT_CONNECTIONS=0` to disable (default in `run-benchmark.sh`).

Native ~60s checks (no Docker): `./scripts/run-native.sh 0 0 100 200` (one throwaway Postgres + cell server, provision once, then each mix ~60s with optional `RT_CONNECTIONS`). Set `FLUTICS_APPS_DIR`, `FLUTICS_CPUSET=0,1` (server pinning), and `K6_BIN` if k6 is not on `PATH`. CLI, curl, k6, and seeding use `LOADTEST_HTTP_PROXY=http://127.0.0.1:$API_PORT` with org hostnames in URLs when `/etc/hosts` is unavailable. The server runs with `GOMEMLIMIT=1500MiB`. Long native soak: `SOAK_MINUTES=65 ./scripts/run-native.sh 100`; for holds longer than four minutes, set `RT_TOKEN_REFRESH_SEC` (default 240) so streams reconnect before the app token expires.
