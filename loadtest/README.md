# Shared-cell load test

See [docs/operations/load-test.md](../docs/operations/load-test.md) for methodology, resource limits, and results.

Quick start:

```bash
# needs docker, go, node, python3 and k6
git clone https://github.com/flutics/flutics-apps /tmp/flutics-apps   # or set FLUTICS_APPS_DIR
# optional: export LOADTEST_PASSWORD=...  (else provision generates one into .loadtest-password)
./scripts/run-benchmark.sh small   # starts the stack, provisions it, then runs k6
./scripts/run-benchmark.sh large --no-provision
```
