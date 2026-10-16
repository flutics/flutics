#!/usr/bin/env bash
# Typecheck and lint staged TypeScript under web/ and examples/.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
mapfile -t files < <(git diff --cached --name-only --diff-filter=ACM | grep -E '^(web/|examples/).*\.(ts|tsx)$' || true)
if ((${#files[@]} == 0)); then
  exit 0
fi
cd "$root/web"
npm run typecheck
npm run typecheck:examples
npm run lint
