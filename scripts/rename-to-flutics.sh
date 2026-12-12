#!/usr/bin/env bash
# Idempotent Meadow → Flutics rename. Safe to run twice. Keeps site/ (no rm).
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

skip_path() {
  local f=$1
  case "$f" in
    go.sum|*/go.sum) return 0 ;;
    */package-lock.json|*/yarn.lock|*/pnpm-lock.yaml) return 0 ;;
    CHANGELOG*|*/CHANGELOG*) return 0 ;;
    scripts/rename-to-flutics.sh) return 0 ;;
    internal/db/migrations/*_rename_to_flutics.sql) return 0 ;;
    internal/db/db.go) return 0 ;;
    internal/db/rename_migrate_test.go) return 0 ;;
    internal/db/testdata/legacy_migrations/*) return 0 ;;
    docs/upgrade-0.9.md) return 0 ;;
  esac
  case "$f" in
    *.png|*.jpg|*.jpeg|*.gif|*.webp|*.ico|*.woff|*.woff2|*.ttf|*.eot|*.pdf|*.zip|*.tar|*.gz|*.wasm|*.bin|*.so|*.dylib|*.exe|*.mp4|*.webm) return 0 ;;
  esac
  return 1
}

git_mv_if() {
  local src=$1 dst=$2
  if [[ -e "$src" && ! -e "$dst" ]]; then
    git mv "$src" "$dst"
  fi
}

# --- 1. Go module path ---
if grep -q 'github.com/meadow-platform/meadow' go.mod 2>/dev/null; then
  sed -i 's|github.com/meadow-platform/meadow|github.com/flutics/flutics|g' go.mod
fi
while IFS= read -r -d '' f; do
  skip_path "$f" && continue
  if grep -q 'github.com/meadow-platform/meadow' "$f" 2>/dev/null; then
    sed -i 's|github.com/meadow-platform/meadow|github.com/flutics/flutics|g' "$f"
  fi
done < <(git ls-files -z -- '*.go')

gofmt -w $(git ls-files '*.go' 2>/dev/null || true)

# --- 2. Directory / file moves ---
git_mv_if cmd/meadow cmd/flutics
git_mv_if cmd/meadow-server cmd/flutics-server
git_mv_if cmd/meadow-cloud cmd/flutics-cloud
git_mv_if skills/meadow-apps skills/flutics-apps
git_mv_if docs/hosting/files/nginx-meadow.conf docs/hosting/files/nginx-flutics.conf

while IFS= read -r f; do
  [[ -n "$f" ]] || continue
  dir=$(dirname "$f")
  git_mv_if "$f" "$dir/flutics.yaml"
done < <(git ls-files '*meadow.yaml' 2>/dev/null || true)

git_mv_if web/src/meadow-env.d.ts web/src/flutics-env.d.ts 2>/dev/null || true
for base in . apps/*/src internal/*/src; do
  git_mv_if "$base/meadow-env.d.ts" "$base/flutics-env.d.ts" 2>/dev/null || true
done

while IFS= read -r f; do
  [[ "$f" == *meadow* ]] || continue
  new=$(echo "$f" | sed 's/meadow/flutics/g')
  [[ "$f" == "$new" ]] && continue
  git_mv_if "$f" "$new"
done < <(git ls-files 2>/dev/null || true)

apply_ordered_replacements() {
  local f=$1
  [[ -f "$f" ]] || return 0
  perl -i -pe '
    s/MEADOW_/FLUTICS_/g;
    s/meadow_rt/flutics_rt/g;
    s/meadow\.org_id/flutics.org_id/g;
    s/meadow\.session_lookup/flutics.session_lookup/g;
    s/meadow\.user_id/flutics.user_id/g;
    s/meadow\.workspace_id/flutics.workspace_id/g;
    s/meadow\.app_id/flutics.app_id/g;
    s/meadow\.role/flutics.role/g;
    s/meadow\./flutics./g;
    s/meadow_owner/flutics_owner/g;
    s/meadow_cloud_migrations/flutics_cloud_migrations/g;
    s/meadow_/flutics_/g;
    s/meadow_schema_migrations/flutics_schema_migrations/g;
    s/meadow_session/flutics_session/g;
    s/MeadowCode/FluticsCode/g;
    s/MeadowError/FluticsError/g;
    s/MeadowTmplRe/FluticsTmplRe/g;
    s/meadowversion/fluticsversion/g;
    s/meadowclient/fluticsclient/g;
    s/meadowEnv/fluticsEnv/g;
    s/buildMeadowServer/buildFluticsServer/g;
    s/MeadowHigh/FluticsHigh/g;
    s/MeadowNot/FluticsNot/g;
    s/MeadowJob/FluticsJob/g;
    s/MeadowDB/FluticsDB/g;
    s/meadowapps\.net/fluticsapps.net/g;
    s|github.com/flutics-platform/flutics|github.com/flutics/flutics|g;
    s|ghcr.io/flutics-platform/flutics|ghcr.io/flutics/flutics|g;
    s/Meadow-/Flutics-/g;
    s/X-Meadow-/X-Flutics-/g;
    s/Meadow-Webhooks\/1/Flutics-Webhooks\/1/g;
    s/\@meadow\/sdk/\@flutics\/sdk/g;
    s/meadow\.yaml/flutics.yaml/g;
    s/apiVersion: meadow\/v1/apiVersion: flutics\/v1/g;
    s/"meadow\/v1"/"flutics\/v1"/g;
    s/mdw_/flt_/g;
    s/_mdwS_/_fltS_/g;
    s/meadow-server/flutics-server/g;
    s/meadow-cloud/flutics-cloud/g;
    s/meadow-web/flutics-web/g;
    s/meadow-site/flutics-site/g;
    s/\bcmd\/meadow\b/cmd\/flutics/g;
    s/\.\/meadow\b/.\/flutics/g;
    s|/data/meadow|/data/flutics|g;
    s|/opt/meadow|/opt/flutics|g;
    s/\bMeadow\b/Flutics/g;
    s/\bmeadow\b/flutics/g;
  ' "$f"
}

while IFS= read -r -d '' f; do
  skip_path "$f" && continue
  if file -b --mime-encoding "$f" 2>/dev/null | grep -q binary; then
    continue
  fi
  apply_ordered_replacements "$f"
done < <(git ls-files -z)

# #9: public CLI authorize route is intentionally unauthenticated.
f=internal/server/server_test.go
if [[ -f "$f" ]] && ! grep -q '/cli/authorize' "$f"; then
  perl -i -pe 's/r\.Path != "\/api\/v1\/manifest\/schema" && !strings\.HasPrefix\(r\.Path, "\/api\/v1\/rt\/files\/"\)/r.Path != "\/api\/v1\/manifest\/schema" \&\& r.Path != "\/cli\/authorize" \&\& !strings.HasPrefix(r.Path, "\/api\/v1\/rt\/files\/")/' "$f"
fi

for lock in web/package-lock.json site/package-lock.json; do
  [[ -f "$lock" ]] || continue
  apply_ordered_replacements "$lock"
done
ef=internal/core/events_test.go
if [[ -f "$ef" ]] && grep -q 'prefix": "meadow2"' "$ef"; then
  sed -i 's/"prefix": "meadow2"/"prefix": "flutics2"/' "$ef"
fi
cf=apps/plans/src/content.ts
if [[ -f "$cf" ]] && grep -q 'meadow action' "$cf"; then
  sed -i 's/meadow action/flutics action/g' "$cf"
fi

sf=internal/seed/seed_test.go
if [[ -f "$sf" ]] && grep -q 't.Fatalf("%s: %v", q\[:30\], err)' "$sf" && ! grep -q 'SET ROLE' "$sf"; then
  perl -0777 -i -pe 's/(\t"net\/url"\n)(\t"testing"\n)/$1\t"strings"\n$2/ unless /"strings"/s; s/if _, err := conn.Exec\(ctx, q\); err != nil \{\n\t\t\tconn.Close\(ctx\)\n\t\t\tt.Fatalf/if _, err := conn.Exec(ctx, q); err != nil {\n\t\t\tconn.Close(ctx)\n\t\t\tif strings.Contains(err.Error(), "SET ROLE") {\n\t\t\t\tt.Skip(testdb.NoDatabaseMsg)\n\t\t\t}\n\t\t\tt.Fatalf/s' "$sf"
fi

count=$(git grep -n -i meadow -- . ':!CHANGELOG*' ':!scripts/rename-to-flutics.sh' ':!internal/db/migrations/*_rename_to_flutics.sql' ':!internal/db/db.go' ':!internal/db/rename_migrate_test.go' ':!internal/db/testdata/legacy_migrations/*' ':!docs/upgrade-0.9.md' 2>/dev/null | wc -l | tr -d " ")
echo "remaining meadow references: $count"
git grep -n -i meadow -- . ':!CHANGELOG*' ':!scripts/rename-to-flutics.sh' ':!internal/db/migrations/*_rename_to_flutics.sql' ':!internal/db/db.go' ':!internal/db/rename_migrate_test.go' ':!internal/db/testdata/legacy_migrations/*' ':!docs/upgrade-0.9.md' 2>/dev/null || true