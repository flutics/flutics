#!/usr/bin/env bash
# Prints the load-test user password (env, or file written by provision.sh).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
if [ -n "${LOADTEST_PASSWORD:-}" ]; then
  printf '%s' "$LOADTEST_PASSWORD"
  exit 0
fi
if [ -f "$ROOT/.loadtest-password" ]; then
  cat "$ROOT/.loadtest-password"
  exit 0
fi
echo "load-password: set LOADTEST_PASSWORD or run loadtest/scripts/provision.sh" >&2
exit 1
