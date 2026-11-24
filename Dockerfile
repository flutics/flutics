# syntax=docker/dockerfile:1

# 1. Shell SPA + app toolchain (React, antd, SDK served on the content origin)
# Built on the build platform: the bundle is static, and esbuild crashes under
# QEMU when cross-building linux/amd64 on Apple Silicon.
FROM --platform=$BUILDPLATFORM node:20-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# 2. Go binaries (pg_query_go needs cgo)
FROM golang:1.27-alpine AS go
RUN apk add --no-cache build-base git
WORKDIR /src
ENV GOTOOLCHAIN=local CGO_ENABLED=1
ARG VERSION=0.0.0-dev
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
RUN go build -trimpath -ldflags="-s -w -X github.com/meadow-platform/meadow/internal/version.Version=${VERSION}" -o /out/meadow-server ./cmd/meadow-server \
 && go build -trimpath -ldflags="-s -w -X github.com/meadow-platform/meadow/internal/version.Version=${VERSION}" -o /out/flutics-server ./cmd/flutics-server

# 3. Runtime
FROM alpine:3.21
ARG UPDATE_IMAGE=
RUN apk add --no-cache ca-certificates tzdata postgresql17-client \
 && adduser -D -u 10001 meadow
WORKDIR /app
COPY --from=go /out/meadow-server /usr/local/bin/meadow-server
COPY --from=go /out/flutics-server /usr/local/bin/flutics-server
COPY --from=web /src/web/dist ./web/dist
COPY --from=web /src/web/dist-toolchain ./web/dist-toolchain
RUN mkdir -p /app/data && chown meadow /app/data
USER meadow
ENV MEADOW_ADDR=:8080 \
    MEADOW_CONTENT_ADDR=:8081 \
    MEADOW_DATA_DIR=/app/data \
    MEADOW_WEB_DIR=/app/web/dist \
    MEADOW_TOOLCHAIN_DIR=/app/web/dist-toolchain \
    MEADOW_UPDATE_IMAGE=${UPDATE_IMAGE} \
    MEADOW_LOG_FORMAT=json
EXPOSE 8080 8081
# Liveness only; load balancers should use /readyz.
HEALTHCHECK --interval=10s --timeout=3s --retries=6 CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
STOPSIGNAL SIGTERM
ENTRYPOINT ["meadow-server"]
