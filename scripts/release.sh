#!/usr/bin/env bash
# Build, smoke-test, and optionally push the all-in-one Flutics image.
# Canonical release path (Origin maintainers); forks may use .github/workflows/release.yml.
#
# Usage:
#   git checkout vX.Y.Z    # VERSION file must match
#   IMAGE=example/flutics PUSH=1 ./scripts/release.sh
#   make release IMAGE=example/flutics PUSH=1
#
# Requires: clean tree, docker logged in when PUSH=1, Postgres for go test (skips if absent).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="$(tr -d '[:space:]' < "$ROOT/VERSION")"
IMAGE="${IMAGE:-example/flutics}"
DOCKER="${DOCKER:-docker}"
PUSH="${PUSH:-}"

# ponytail: DOCKER may be "sudo docker"
# shellcheck disable=SC2086
dck() { $DOCKER "$@"; }

die() {
  echo "release: $*" >&2
  exit 1
}

if [[ -n "$(git -C "$ROOT" status --porcelain)" ]]; then
  die "working tree is not clean (commit or stash changes first)"
fi

tag="v${VERSION}"
head_tag="$(git -C "$ROOT" describe --tags --exact-match HEAD 2>/dev/null || true)"
if [[ "$head_tag" != "$tag" ]]; then
  die "HEAD must be exactly ${tag} (got: ${head_tag:-no tag})"
fi

major="${VERSION%%.*}"
rest="${VERSION#*.}"
minor="${major}.${rest%%.*}"

echo "==> go vet"
( cd "$ROOT" && go vet ./... )

echo "==> go test"
( cd "$ROOT" && go test ./... )

echo "==> build aio image ${IMAGE}"
IMAGE="$IMAGE" DOCKER="$DOCKER" "$ROOT/scripts/build-aio.sh"

container=""
data_dir=""
cleanup() {
  if [[ -n "$container" ]]; then
    dck rm -f "$container" >/dev/null 2>&1 || true
  fi
  if [[ -n "$data_dir" && -d "$data_dir" ]]; then
    if ! rm -rf "$data_dir" 2>/dev/null; then
      dck run --rm -v "${data_dir}:/data" alpine sh -c 'rm -rf /data/* /data/.[!.]* /data/..?*' >/dev/null 2>&1 || true
      rmdir "$data_dir" 2>/dev/null || true
    fi
  fi
}
trap cleanup EXIT

container="flutics-release-smoke-$$"
data_dir="$(mktemp -d)"
chmod 755 "$data_dir"
image_ref="${IMAGE}:${VERSION}"

echo "==> smoke test ${image_ref}"
dck run -d --name "$container" \
  -v "${data_dir}:/data" \
  -e FLUTICS_PUBLIC_URL=https://release-smoke.example \
  -e FLUTICS_CONTENT_URL=https://apps.release-smoke.example.net \
  -e FLUTICS_BOOTSTRAP_ADMIN_EMAIL=admin@release-smoke.example \
  -e FLUTICS_BOOTSTRAP_ADMIN_PASSWORD=release-smoke-pass \
  -e FLUTICS_TELEMETRY=off \
  -p 127.0.0.1:0:8080 \
  "${image_ref}" >/dev/null

port=""
for _ in $(seq 1 120); do
  port="$(dck port "$container" 8080 2>/dev/null | sed -n 's/.*://p' | head -1)"
  if [[ -n "$port" ]] && curl -sf "http://127.0.0.1:${port}/healthz" >/dev/null 2>&1; then
    break
  fi
  sleep 2
done
[[ -n "$port" ]] || die "timed out waiting for /healthz"

got_version="$(dck exec "$container" su-exec flutics flutics-server -version 2>/dev/null || true)"
[[ "$got_version" == "$VERSION" ]] || die "version mismatch: expected ${VERSION}, got ${got_version:-<empty>}"

echo "==> smoke ok (healthz on :${port}, version ${got_version})"

tags=( "${VERSION}" "${minor}" "${major}" latest )
if [[ "$PUSH" != "1" ]]; then
  echo "==> dry run (set PUSH=1 to push ${IMAGE} tags: ${tags[*]})"
  exit 0
fi

echo "==> pushing ${IMAGE}"
for t in "${tags[@]}"; do
  dck push "${IMAGE}:${t}"
done

digest="$(dck inspect -f '{{index .RepoDigests 0}}' "${image_ref}" 2>/dev/null || true)"
if [[ -z "$digest" || "$digest" == "<no value>" ]]; then
  digest="$(dck image inspect -f '{{join .RepoDigests "\n"}}' "${image_ref}" | head -1)"
fi
echo "==> pushed ${image_ref}"
echo "    digest: ${digest:-unknown (run docker inspect after pull)}"
