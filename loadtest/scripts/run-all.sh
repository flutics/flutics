#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
K6_SMALL=0
K6_LARGE=0
"$ROOT/scripts/run-benchmark.sh" small || K6_SMALL=$?
"$ROOT/scripts/run-benchmark.sh" large --no-provision || K6_LARGE=$?
echo "== run-all done (k6 exit codes: small=$K6_SMALL large=$K6_LARGE)"
[ "$K6_SMALL" -eq 0 ] && [ "$K6_LARGE" -eq 0 ]
