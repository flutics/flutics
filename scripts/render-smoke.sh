#!/usr/bin/env bash
# Smoke-test the public Render demo (defaults match render.yaml).
set -euo pipefail
BASE="${FLUTICS_PUBLIC_URL:-https://flutics-demo.onrender.com}"
CONTENT="${FLUTICS_CONTENT_URL:-https://flutics-demo-content.onrender.com}"

echo "==> $BASE /readyz"
curl -sf "$BASE/readyz" | head -1

echo "==> $BASE /healthz"
curl -sf "$BASE/healthz" | head -1

echo "==> manifest schema includes transaction actions"
if ! curl -sf "$BASE/api/v1/manifest/schema" | grep -q transaction; then
  echo "WARN: schema has no 'transaction' kind — deploy may still be on an older commit"
  exit 1
fi

echo "==> $CONTENT /healthz (content origin)"
curl -sf "$CONTENT/healthz" | head -1

echo "==> ok"
