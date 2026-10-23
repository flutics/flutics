#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="$(tr -d '[:space:]' < "$ROOT/VERSION")"
IMAGE="${IMAGE:-<dockerhub-user>/meadow}"
DOCKER="${DOCKER:-docker}"
MAJOR="${VERSION%%.*}"
REST="${VERSION#*.}"
MINOR="${MAJOR}.${REST%%.*}"
# shellcheck disable=SC2086
exec $DOCKER build -f "$ROOT/Dockerfile.aio" \
  --build-arg "VERSION=${VERSION}" \
  --build-arg "UPDATE_IMAGE=${IMAGE}" \
  -t "${IMAGE}:${VERSION}" \
  -t "${IMAGE}:${MINOR}" \
  -t "${IMAGE}:${MAJOR}" \
  -t "${IMAGE}:latest" \
  "$ROOT"
