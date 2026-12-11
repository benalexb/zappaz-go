# syntax=docker/dockerfile:1.7
FROM oven/bun:1.4.5-alpine@sha256:da816670775f4c2b4e990b6b1847cf5540dcdc721a42033dd331ce7a88ba6a3b AS web
WORKDIR /src/web
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY web/ ./
RUN mkdir -p ../internal/web/dist && bun run build

FROM golang:1.27.4-alpine3.24@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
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

FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
RUN apk add --no-cache ffmpeg ca-certificates tzdata \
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
