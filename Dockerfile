# syntax=docker/dockerfile:1@sha256:5ced2b5924f16646d161345ccad27201d92ad077c3037ad9eff7b630528fbf12

# 1. Shell SPA + app toolchain (React, antd, SDK served on the content origin)
# Built on the build platform: the bundle is static, and esbuild crashes under
# QEMU when cross-building linux/amd64 on Apple Silicon.
FROM --platform=$BUILDPLATFORM node:20-alpine@sha256:afdf98210b07b586eb71fa22ba2e432e058e4cd1304d31ed60888755b8c865fb AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# 2. Go binaries (pg_query_go needs cgo)
FROM golang:1.27-alpine@sha256:bb0124fdd77229d64a02467c0767f5b4f5909e3a16698c50044e5c9c972eddc5 AS go
RUN apk add --no-cache build-base git
WORKDIR /src
ENV GOTOOLCHAIN=local CGO_ENABLED=1
# Release version stamped into the binary. Pass it (the release workflow and
# scripts/build-aio.sh do); when empty the binary falls back to Go's VCS stamp,
# but .git is excluded from this build context.
ARG FLUTICS_VERSION=
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
RUN VERSION_LDFLAG=""; \
    if [ -n "${FLUTICS_VERSION}" ]; then \
      VERSION_LDFLAG="-X github.com/flutics/flutics/internal/version.Version=${FLUTICS_VERSION}"; \
    fi; \
    go build -trimpath -ldflags="-s -w ${VERSION_LDFLAG}" -o /out/flutics-server ./cmd/flutics-server

# 3. Runtime
FROM alpine:3.21@sha256:2d8a11041a92082ba21e364dec73559ce44f1de69b60fa68315f6d3774e59117
ARG UPDATE_IMAGE=
RUN apk add --no-cache ca-certificates tzdata postgresql17-client \
 && adduser -D -u 10001 flutics
WORKDIR /app
COPY --from=go /out/flutics-server /usr/local/bin/
COPY --from=web /src/web/dist ./web/dist
COPY --from=web /src/web/dist-toolchain ./web/dist-toolchain
# After the COPY, so the layer cache never serves an old upgrade: the pinned base
# image lags behind Alpine's security fixes.
RUN apk upgrade --no-cache \
 && mkdir -p /app/data && chown flutics /app/data
USER flutics
ENV FLUTICS_ADDR=:8080 \
    FLUTICS_CONTENT_ADDR=:8081 \
    FLUTICS_DATA_DIR=/app/data \
    FLUTICS_WEB_DIR=/app/web/dist \
    FLUTICS_TOOLCHAIN_DIR=/app/web/dist-toolchain \
    FLUTICS_UPDATE_IMAGE=${UPDATE_IMAGE} \
    FLUTICS_LOG_FORMAT=json
EXPOSE 8080 8081
# Liveness only; load balancers should use /readyz.
HEALTHCHECK --interval=10s --timeout=3s --retries=6 CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
STOPSIGNAL SIGTERM
ENTRYPOINT ["flutics-server"]
