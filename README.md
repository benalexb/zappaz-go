# Zappaz

Self-hosted WhatsApp API. A single Go binary serves the API, the WebSocket, MCP, the OpenAPI documentation and the React interface.

Zappaz uses the [whatsmeow](https://github.com/tulir/whatsmeow) library and is not affiliated with, authorized by or endorsed by WhatsApp or Meta. The integration does not use the official WhatsApp API and may be subject to changes or interruptions. Assess the applicable terms, data privacy and the risk of account restriction before using the service.

## Features

- WhatsApp sessions through whatsmeow.
- Text, image, video, audio, document, contact and location messages.
- Webhooks, with live delivery logs over the interface's shared WebSocket.
- Authentication with an HttpOnly cookie, and API keys that are global or limited to one session.
- PostgreSQL, with goose migrations and sqlc queries.
- Interface in English, Brazilian Portuguese and Spanish, with a language picker ([details](docs/frontend.md#languages)).
- Installable PWA, with an update notice and a screen for when the connection is unavailable ([details](docs/frontend.md#pwa-and-installation)).
- MCP at `/mcp` ([configuration](docs/mcp.md)).
- Chat translation of what you read and what you write, and voice messages as text, with the user's own key at OpenRouter, OpenAI, Anthropic or a compatible service ([details](docs/chat/translation.md)). Models on a local network [do not work](docs/ai-providers.md).
- TypeScript SDK: [@zappaz/zappaz-lite-sdk](https://www.npmjs.com/package/@zappaz/zappaz-lite-sdk) ([guide](docs/sdk.md)).

## Structure

```text
zappaz-go/
├── cmd/zappaz/           # binary
├── internal/             # API, auth, realtime, database
├── web/                  # React 19 + Vite
├── docker/               # development PostgreSQL and Docker image
├── docs/
└── Makefile
```

## Local setup

Prerequisites: Go 1.27, Bun 1.5.x, Docker, and gcc or clang.

```bash
git clone https://github.com/benalexb/zappaz-go.git
cd zappaz-go
cp .env.example .env
```

In `.env`, set `CLIENT_SECRET` to the output of `openssl rand -hex 32`, and set `ADMIN_EMAIL` and `ADMIN_PASSWORD` (8 to 128 characters). Check `DATABASE_URL`; the example value matches the database that `make dev-db` starts. Do not use the example values in production.

```bash
(cd web && bun install --frozen-lockfile)
make dev-db
make dev
```

Open `http://localhost:5173` and sign in with the administrator from `.env`. The API responds at `http://localhost:3001` (`GET /health`). The frontend uses the same origin, through a local proxy. There are no frontend environment variables.

On the first startup with no users, the process creates the administrator. Later restarts keep a password changed in the interface. To recover access, see [deployment](docs/deployment.md).

## Commands

```bash
make dev          # API and Vite
make dev-db       # PostgreSQL 17
make check        # code generation, lint and tests
make build        # binary at bin/zappaz, with the interface embedded
make size         # runs make build and fails if the binary is 40 MB or larger
make docker       # Docker image
```

`./bin/zappaz` also accepts `migrate`, `create-admin`, `healthcheck` and `version`.

### Tests outside CI

The load test and the real WhatsApp test sit behind build tags and do not run in `make check` or in CI.

```bash
# Load: 60 s on one session, then 60 s on four sessions at once (target of 1,000/s in total)
go test -tags load -run TestInboundHandle -v -timeout 10m ./internal/testutil/load

# Comparison with zappaz-lite, without WhatsApp: see docs/benchmarks/README.md
make bench-build && bun tools/bench/run.ts footprint

# Real WhatsApp: pairs a new session, exchanges a message and a poll vote with another account, and logs out
ZAPPAZ_TEST_DATABASE_URL='postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable' \
ZAPPAZ_WA_PEER=5511999999999 \
go test -tags whatsapp -run TestWhatsApp -v -timeout 10m ./internal/wa
```

The WhatsApp test is skipped when either variable is missing. Use test accounts only, never a personal number. It prints the QR code as text and writes a PNG to a temporary directory; scan it from "Linked devices" on the test phone. Then reply to the message and vote in the poll from the `ZAPPAZ_WA_PEER` phone. Each step waits up to 2 minutes. If the test fails after pairing, it tries to log out so that no linked device is left on the phone.

## Tools

- Go `1.27.5` (`go 1.26.0` in `go.mod`, toolchain `go1.27.5`)
- Bun 1.5.x
- Docker, for PostgreSQL 17 and the production image
- `ffmpeg` and `ffprobe`
- `pdftotext` and `pdfinfo` (packages `poppler-utils` and `poppler-data`, or `poppler` in Homebrew)
- gcc or clang, for `go test -race`
- sqlc v1.31.1
- golangci-lint v2.15.0
- govulncheck v1.10.0 (`golang.org/x/vuln`)

```bash
curl -fsSL -o /tmp/sqlc.tar.gz https://github.com/sqlc-dev/sqlc/releases/download/v1.31.1/sqlc_1.31.1_linux_amd64.tar.gz
tar -C "$(go env GOPATH)/bin" -xzf /tmp/sqlc.tar.gz sqlc

go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
go install golang.org/x/vuln/cmd/govulncheck@v1.10.0
```

The `sqlc/sqlc:1.31.1` image is the alternative when the binary cannot be installed.
