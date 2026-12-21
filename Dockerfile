# YMReader — independent GPL-3.0 fork of Nowen Reader by cropflre and contributors.
# Build the SPA on the builder's native architecture, then cross-compile Go.
FROM --platform=$BUILDPLATFORM node:22-alpine AS frontend-builder
WORKDIR /frontend
COPY frontend/package.json frontend/package-lock.json ./
ARG NPM_REGISTRY=https://registry.npmjs.org
RUN npm ci --include=dev --registry="$NPM_REGISTRY"
COPY frontend/ ./
RUN npm run build:all && test -s /web/dist/index.html

FROM --platform=$BUILDPLATFORM golang:1.23 AS builder
WORKDIR /build
# A pipe allows fallback on I/O errors as well as missing modules.
ARG GOPROXY="https://proxy.golang.org|direct"
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY web/*.go ./web/
COPY --from=frontend-builder /web/dist/ ./web/dist/

ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=local
ARG BUILD_TIME
ARG GIT_COMMIT=unknown
# Keep the executable path expected by docker-entrypoint.sh.
RUN BUILD_TIME=${BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)} && \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
    -ldflags="-s -w \
      -X main.Version=${VERSION} \
      -X main.BuildTime=${BUILD_TIME} \
      -X main.GitCommit=${GIT_COMMIT}" \
    -o nowen-reader ./cmd/server

FROM alpine:3.23
LABEL org.opencontainers.image.title="YMReader" \
      org.opencontainers.image.authors="YM040923" \
      org.opencontainers.image.source="https://github.com/YM040923/ymreader" \
      org.opencontainers.image.licenses="GPL-3.0" \
      org.opencontainers.image.description="Independent fork of NowenReader by Nowen"

# Prefer the official repositories. Retry the same signed release on a second
# mirror if the index or a package download fails; never persist the fallback.
ARG APK_FALLBACK=https://mirrors.aliyun.com/alpine
RUN set -eu; \
    set -- 7zip mupdf-tools poppler-utils libwebp-tools ffmpeg tini su-exec ca-certificates tzdata; \
    if ! apk add --no-cache "$@"; then \
        sed "s|https://dl-cdn.alpinelinux.org/alpine|${APK_FALLBACK}|g" /etc/apk/repositories > /tmp/apk-repositories; \
        apk --repositories-file /tmp/apk-repositories add --no-cache "$@"; \
        rm /tmp/apk-repositories; \
    fi

RUN addgroup -g 1001 -S appgroup && adduser -u 1001 -S appuser -G appgroup && \
    mkdir -p /usr/share/doc/ymreader && \
    apk info -v | sort > /usr/share/doc/ymreader/packages.txt && \
    for tool in 7z mutool pdftoppm pdfinfo cwebp ffmpeg flock; do command -v "$tool" || exit 1; done
WORKDIR /app
COPY --from=builder /build/nowen-reader .
COPY LICENSE THIRD_PARTY_NOTICES.md /usr/share/doc/ymreader/
COPY licenses/ /usr/share/doc/ymreader/licenses/
COPY --chown=appuser:appgroup docker-entrypoint.sh /docker-entrypoint.sh
RUN sed -i 's/\r$//' /docker-entrypoint.sh && chmod 755 /docker-entrypoint.sh
RUN mkdir -p /data /app/comics /app/novels /app/.cache/thumbnails /app/.cache/pages && \
    chown -R appuser:appgroup /data /app

ENV GIN_MODE=release \
    PORT=3000 \
    DATABASE_URL=/data/nowen-reader.db \
    COMICS_DIR=/app/comics \
    NOVELS_DIR=/app/novels \
    DATA_DIR=/app/.cache \
    PUID=1001 \
    PGID=1001 \
    TZ=Asia/Shanghai

EXPOSE 3000
VOLUME ["/data", "/app/comics", "/app/novels", "/app/.cache"]

# The entrypoint fixes bind-mount permissions, then drops to appuser via su-exec.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD base_path="${BASE_PATH:-/}"; \
        case "$base_path" in \
          /) base_path="" ;; \
          /*) base_path="${base_path%/}" ;; \
          *) base_path="/${base_path%/}" ;; \
        esac; \
        wget -q --spider -Y off "http://localhost:${PORT:-3000}${base_path}/api/health" || exit 1

ENTRYPOINT ["/sbin/tini", "--"]
CMD ["/docker-entrypoint.sh"]
