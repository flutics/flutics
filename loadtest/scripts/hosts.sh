#!/usr/bin/env bash
# Maps org hostnames used by the load test to 127.0.0.1 (idempotent).
# Native runs with LOADTEST_HTTP_PROXY skip this (see loadtest/scripts/run-native.sh).
set -euo pipefail
add_host() {
  local host=$1
  if grep -q "[[:space:]]$host" /etc/hosts 2>/dev/null; then
    return 0
  fi
  if [ -n "${LOADTEST_HTTP_PROXY:-}" ]; then
    return 0
  fi
  echo "127.0.0.1 $host" | sudo tee -a /etc/hosts >/dev/null
}
for i in $(seq 1 5); do
  add_host "org${i}.cells.test"
done
for h in cells.test content.test; do
  add_host "$h"
done
