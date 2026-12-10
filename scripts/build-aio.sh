#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="$(tr -d '[:space:]' < "$ROOT/VERSION")"
IMAGE="${IMAGE:-<dockerhub-user>/flutics}"
DOCKER="${DOCKER:-docker}"
MAJOR="${VERSION%%.*}"
REST="${VERSION#*.}"
MINOR="${MAJOR}.${REST%%.*}"
# Dockerfile.aio is built FROM the server image, so build that first.
# BASE_IMAGE names the tag to build (or reuse); set BASE_IMAGE_REUSE=1 to skip
# the build and use an image that already carries that tag.
BASE_IMAGE="${BASE_IMAGE:-flutics:server-${VERSION}}"
if [ -z "${BASE_IMAGE_REUSE:-}" ]; then
  $DOCKER build -f "$ROOT/Dockerfile" \
    --build-arg "FLUTICS_VERSION=${VERSION}" \
    -t "$BASE_IMAGE" \
    "$ROOT"
fi
# shellcheck disable=SC2086
exec $DOCKER build -f "$ROOT/Dockerfile.aio" \
  --build-arg "BASE_IMAGE=${BASE_IMAGE}" \
  --build-arg "UPDATE_IMAGE=${IMAGE}" \
  -t "${IMAGE}:${VERSION}" \
  -t "${IMAGE}:${MINOR}" \
  -t "${IMAGE}:${MAJOR}" \
  -t "${IMAGE}:latest" \
  "$ROOT"
