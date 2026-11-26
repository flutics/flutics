#!/usr/bin/env bash
# Fail when production Go inserts into org-scoped RLS tables omit org_id.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"
go test ./internal/core -run TestOrgScopedInsertsDeclareOrgID -count=1