#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"
git config core.hooksPath .githooks
chmod +x .githooks/pre-commit scripts/pre-commit.sh scripts/install-git-hooks.sh 2>/dev/null || true
echo "Git hooks installed (core.hooksPath=.githooks)."
