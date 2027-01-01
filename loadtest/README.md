# Shared-cell load test

See [docs/operations/load-test.md](../docs/operations/load-test.md) for methodology, resource limits, and results.

Quick start:

```bash
./scripts/gen-env.sh
sudo ./scripts/hosts.sh
# optional: export LOADTEST_PASSWORD=...  (else provision generates one into .loadtest-password)
FLUTICS_DISABLE_RATE_LIMIT=1 ./scripts/provision.sh
./scripts/run-benchmark.sh small
./scripts/run-benchmark.sh large --no-provision
```