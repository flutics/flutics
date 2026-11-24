#!/bin/sh
# Fast local gate. --staged: only staged Go packages. Otherwise PKGS="./a ./b" or all changed vs origin/main.
set -eu
if [ "${1:-}" = "--staged" ]; then FILES=$(git diff --cached --name-only --diff-filter=ACMR -- '*.go'); else FILES=$(git diff --name-only --diff-filter=ACMR origin/main... -- '*.go'); fi
[ -n "${PKGS:-}" ] || PKGS=$(printf '%s\n' $FILES | xargs -r -n1 dirname | sort -u | sed 's#^#./#')
[ -n "$FILES$PKGS" ] || { echo "check: no Go changes"; exit 0; }
BAD=$(printf '%s\n' $FILES | xargs -r gofmt -l); [ -z "$BAD" ] || { echo "gofmt needed:"; echo "$BAD"; exit 1; }
go vet $PKGS
# DB-backed tests: make test-db PKGS=...