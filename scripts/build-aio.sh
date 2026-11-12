#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="$(tr -d '[:space:]' < "$ROOT/VERSION")"
IMAGE="${IMAGE:-<dockerhub-user>/meadow}"
DOCKER="${DOCKER:-docker}"
MAJOR="${VERSION%%.*}"
REST="${VERSION#*.}"
MINOR="${MAJOR}.${REST%%.*}"
# Dockerfile.aio is built FROM the server image, so build that first. Set
# BASE_IMAGE to reuse an existing one instead of building it again.
BASE_IMAGE="${BASE_IMAGE:-meadow:server-${VERSION}}"
if [ -z "${BASE_IMAGE_REUSE:-}" ]; then
  $DOCKER build -f "$ROOT/Dockerfile" \
    --build-arg "VERSION=${VERSION}" \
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
