#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
"$ROOT/scripts/run-benchmark.sh" small
"$ROOT/scripts/run-benchmark.sh" large --no-provision