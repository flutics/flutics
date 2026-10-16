#!/usr/bin/env bash
# Fast checks on staged files only. Install: make hooks (or scripts/install-git-hooks.sh).
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

mapfile -t staged < <(git diff --cached --name-only --diff-filter=ACM || true)
((${#staged[@]} == 0)) && exit 0

need_web_tsc=false
need_examples_tsc=false
need_web_build=false
ts_eslint=()
js_eslint=()
go_fmt=()

for f in "${staged[@]}"; do
  case "$f" in
    web/*)
      need_web_build=true
      case "$f" in
        *.ts|*.tsx) need_web_tsc=true; ts_eslint+=("$f") ;;
        *.js) js_eslint+=("$f") ;;
      esac
      ;;
    examples/*)
      case "$f" in
        *.ts|*.tsx) need_examples_tsc=true; ts_eslint+=("$f") ;;
        *.js) js_eslint+=("$f") ;;
      esac
      ;;
    *.go) go_fmt+=("$f") ;;
  esac
done

if ((${#go_fmt[@]} > 0)); then
  unformatted="$(gofmt -l "${go_fmt[@]}")"
  if [[ -n "$unformatted" ]]; then
    echo "gofmt: files need formatting:" >&2
    echo "$unformatted" >&2
    exit 1
  fi
  declare -A seen=()
  pkgs=()
  for f in "${go_fmt[@]}"; do
    dir="$(dirname "$f")"
    pkg="./${dir#./}"
    [[ -n "${seen[$pkg]:-}" ]] && continue
    seen[$pkg]=1
    if go list "$pkg" &>/dev/null; then
      pkgs+=("$pkg")
    fi
  done
  if ((${#pkgs[@]} > 0)); then
    go vet "${pkgs[@]}"
  fi
fi

if $need_web_tsc || $need_examples_tsc || ((${#ts_eslint[@]} + ${#js_eslint[@]} > 0)); then
  if [[ ! -d web/node_modules ]]; then
    echo "pre-commit: run (cd web && npm ci) first" >&2
    exit 1
  fi
fi

if $need_web_tsc; then
  (cd web && npm run typecheck)
fi
if $need_examples_tsc; then
  (cd web && npm run typecheck:examples)
fi

if ((${#js_eslint[@]} > 0)); then
  (cd "$root" && npx eslint --config web/eslint.config.js --no-warn-ignored --rule 'no-undef: error' "${js_eslint[@]}")
fi
if ((${#ts_eslint[@]} > 0)); then
  # tsc covers undefined names in .ts/.tsx; eslint catches other issues on touched files.
  (cd "$root" && npx eslint --config web/eslint.config.js --no-warn-ignored "${ts_eslint[@]}")
fi

if $need_web_build; then
  (cd web && npm run build)
fi
