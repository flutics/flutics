#!/usr/bin/env bash
# Writes loadtest/.env.generated (cell secrets + admin token). Safe to delete between runs.
set -euo pipefail
umask 077
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT="$ROOT/.env.generated"
MASTER="${FLUTICS_CELL_MASTER_KEY:-$(openssl rand -base64 32)}"
ADMIN_PLAIN="${FLUTICS_CELL_ADMIN_TOKEN:-loadtest-admin-$(openssl rand -hex 8)}"
ADMIN_SHA=$(printf '%s' "$ADMIN_PLAIN" | sha256sum | awk '{print $1}')
FLUTICS_SECRET="${FLUTICS_SECRET:-loadtest-cell-secret-$(openssl rand -hex 16)}"
cat >"$OUT" <<EOF
FLUTICS_CELL_MASTER_KEY=$MASTER
FLUTICS_CELL_ADMIN_TOKEN_SHA256=$ADMIN_SHA
FLUTICS_SECRET=$FLUTICS_SECRET
# Bearer for setup scripts only (not used by the server):
FLUTICS_CELL_ADMIN_TOKEN=$ADMIN_PLAIN
EOF
chmod 600 "$OUT"
REPO="$(cd "$ROOT/.." && pwd)"
if [ ! -f "$ROOT/.mp-keys/ed25519.pub" ]; then
  (cd "$REPO" && go run ./loadtest/tools/gen-mp-keys)
fi
echo "$OUT"
