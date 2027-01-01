#!/usr/bin/env bash
# Maps org hostnames used by the load test to 127.0.0.1 (idempotent).
set -euo pipefail
for i in $(seq 1 5); do
  host="org${i}.cells.test"
  if ! grep -q "[[:space:]]$host" /etc/hosts 2>/dev/null; then
  echo "127.0.0.1 $host" | sudo tee -a /etc/hosts >/dev/null
  fi
done
for h in cells.test content.test; do
  if ! grep -q "[[:space:]]$h" /etc/hosts 2>/dev/null; then
    echo "127.0.0.1 $h" | sudo tee -a /etc/hosts >/dev/null
  fi
done
