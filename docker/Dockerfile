# syntax=docker/dockerfile:1.7
FROM oven/bun:1.5.0-alpine@sha256:7e147893b5d516a55e86dddb9e2613c9ff255533f43d88ae870f5fc86e897645 AS web
WORKDIR /src/web
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY web/ ./
RUN mkdir -p ../internal/web/dist && bun run build

FROM golang:1.27.5-alpine3.24@sha256:73ccbb50bd7aee45389a12248d61e76f144a841429551fd6208201b535b09868 AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=web /src/internal/web/dist/ ./internal/web/dist/
RUN --mount=type=cache,target=/root/.cache/go-build go run ./internal/web/precompress internal/web/dist
ARG VERSION=dev
ARG COMMIT=
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -ldflags "-s -w -X github.com/benalexb/zappaz-go/internal/buildinfo.Version=${VERSION} -X github.com/benalexb/zappaz-go/internal/buildinfo.Commit=${COMMIT}" \
    -o /out/zappaz ./cmd/zappaz

FROM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e
RUN apk add --no-cache ffmpeg poppler-utils poppler-data ca-certificates tzdata \
 && addgroup -S zappaz && adduser -S -G zappaz -u 10001 zappaz \
 && mkdir -p /app/storage/media && chown -R zappaz:zappaz /app
WORKDIR /app
COPY --from=build /out/zappaz /usr/local/bin/zappaz
USER zappaz
ENV APP_ENV=production PORT=3001 MEDIA_STORAGE_PATH=/app/storage/media
EXPOSE 3001
HEALTHCHECK --interval=15s --timeout=5s --start-period=30s --retries=5 CMD ["zappaz", "healthcheck"]
ENTRYPOINT ["zappaz"]
CMD ["serve"]
