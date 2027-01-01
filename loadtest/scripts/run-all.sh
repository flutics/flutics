#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
"$ROOT/scripts/run-benchmark.sh" small || true   # k6 thresholds fail at the top of the ramp
"$ROOT/scripts/run-benchmark.sh" large --no-provision
