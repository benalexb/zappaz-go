# zappaz-go: Implementation Plan

> **Purpose.** This is the single source of truth for rewriting [zappaz-lite](https://github.com/viiniolliveira/zappaz-lite) (TypeScript, Bun, Baileys) as **zappaz-go**: one Go binary built on [whatsmeow](https://github.com/tulir/whatsmeow) that serves the existing React frontend. The goal is a faster, leaner app with the same product behaviour.
>
> **Audience.** An autonomous coding agent (and its human reviewer). Every section is written to be executed, not just read. When this plan and your intuition disagree, follow the plan. When the plan and the reference source disagree on *behaviour*, the reference source wins unless the difference is listed in [§29 Intentional deviations](#29-intentional-deviations-from-zappaz-lite). When something is genuinely unspecified, choose the simplest behaviour consistent with §1 and record it in `docs/DECISIONS.md`.

**Status of this document:** v1, written 2026-12-01 against these pinned references:

| Reference | Pin | Notes |
|---|---|---|
| zappaz-lite (behaviour reference) | `benalexb/zappaz-lite@3eaffca3f00afcfd796990790b6b2d0b76b1b13a` | MIT licence. A fork of `viiniolliveira/zappaz-lite`. Until 2026-12-25 the pin was `viiniolliveira/zappaz-lite@7a3f9b71e9cd384d8c8098319dfd8ce26d6d2718`; the fork adds two features to it: stored group messages (§14.7) and a configurable session limit per user (`SESSION_QUOTA_PER_USER`, §6.2). 960 files: `server/src` ≈17.6k LOC, `src` (React) ≈31.8k LOC. |
| whatsmeow | `go.mau.fi/whatsmeow v0.0.0-20261130232652-189ca997a8a8` (commit `189ca997a8a8`, 2026-11-30) | `go.mod` needs `go 1.26.0`, toolchain `go1.27.4`. |
| Go toolchain | `go1.27.5` | whatsmeow uses Go 1.26 language features, such as `new(expr)`. |

Every whatsmeow, pgx, coder/websocket, MCP SDK, chi, minio-go, goose, mimetype, go-qrcode and x/image call named in this plan was **checked by compiling a probe program** against the pinned versions. If a name does not compile for you, check that your versions match §5 before you redesign anything.

---

## Table of contents

1. [Goals, non-goals and success criteria](#1-goals-non-goals-and-success-criteria)
2. [Working with the reference code](#2-working-with-the-reference-code)
3. [Architecture overview](#3-architecture-overview)
4. [Repository layout](#4-repository-layout)
5. [Technology stack and pinned dependencies](#5-technology-stack-and-pinned-dependencies)
6. [Configuration](#6-configuration)
7. [Database](#7-database)
8. [HTTP layer](#8-http-layer)
9. [Authentication and authorization](#9-authentication-and-authorization)
10. [Internal event bus](#10-internal-event-bus)
11. [Realtime WebSocket](#11-realtime-websocket)
12. [WhatsApp engine (whatsmeow)](#12-whatsapp-engine-whatsmeow)
13. [Message normalization](#13-message-normalization)
14. [Chat domain](#14-chat-domain)
15. [Sending messages](#15-sending-messages)
16. [Media](#16-media)
17. [Webhooks](#17-webhooks)
18. [Outbound HTTP policy (SSRF)](#18-outbound-http-policy-ssrf)
19. [REST API inventory](#19-rest-api-inventory)
20. [MCP server](#20-mcp-server)
21. [OpenAPI and the docs page](#21-openapi-and-the-docs-page)
22. [Background jobs](#22-background-jobs)
23. [Logging and redaction](#23-logging-and-redaction)
24. [Frontend migration](#24-frontend-migration)
25. [Build, tooling, Docker and CI](#25-build-tooling-docker-and-ci)
26. [Testing strategy](#26-testing-strategy)
27. [Milestones and acceptance criteria](#27-milestones-and-acceptance-criteria)
28. [Parity checklist](#28-parity-checklist)
29. [Intentional deviations from zappaz-lite](#29-intentional-deviations-from-zappaz-lite)
30. [Risks, mitigations and defaults for open questions](#30-risks-mitigations-and-defaults-for-open-questions)
- [Appendix A: TypeScript to Go file map](#appendix-a-typescript-to-go-file-map)
- [Appendix B: Error code catalog](#appendix-b-error-code-catalog)
- [Appendix C: whatsmeow cheat sheet (verified)](#appendix-c-whatsmeow-cheat-sheet-verified)

**Conventions.** **MUST**, **MUST NOT** and **SHOULD** follow RFC 2119. `code` names Go identifiers, files, JSON keys or literal values. "TS" means the zappaz-lite TypeScript implementation. Code, comments, logs, tests and docs are in English. This plan first required user-facing strings and product docs in **Brazilian Portuguese**, copied verbatim from TS. §29.7 entry 56 supersedes that, here and in every section that still asks for pt-BR text.

---

## 1. Goals, non-goals and success criteria

### 1.1 Goals

1. **Behaviour parity.** Every REST endpoint, realtime event, webhook event, MCP tool and UI flow in zappaz-lite works in zappaz-go with the same JSON contracts, except where §29 lists a deliberate change.
2. **One static Go binary** (`zappaz`) that serves the API, the WebSocket, MCP, OpenAPI/docs and the embedded React SPA from a single origin and port.
3. **whatsmeow** replaces Baileys. The whatsmeow `sqlstore` on the same PostgreSQL database replaces `BaileysAuthState`.
4. **Native WebSocket** replaces Socket.IO, with a small TypeScript client that keeps the Socket.IO-style API the frontend already uses, so the frontend diff stays minimal.
5. **Lean and fast.** No JS runtime in production; a small, explicit dependency set (§5); bounded memory under load (semaphores, bounded queues, streaming where it matters).
6. **Security parity or better.** Strict origin checks, SSRF-safe outbound HTTP, request limits, rate limits, redacted logs, CSP and the last-admin protection all carry over.

### 1.2 Non-goals

- Migrating data from an existing zappaz-lite database. The app is unpublished and Baileys auth state cannot be converted to whatsmeow, so WhatsApp sessions must be paired again. Start from an empty database.
- Rewriting the React UI. Only the files listed in §24 change.
- Horizontal scaling. The app is single-instance by design: in-memory budgets, one WhatsApp socket per session, process-local pub/sub. Keep it that way.
- Newsletters/channels, communities management, Facebook/Messenger features, passkey pairing and phone-code pairing. None exist in TS; see §30 for the passkey caveat.
- Changing any user-facing copy, route path or DTO field name not listed in §29.

### 1.3 Success criteria (measured at milestone M12)

| Metric | Target | How to measure |
|---|---|---|
| Functional parity | 100% of §28 checked | Manual and automated checklist |
| Frontend contract | 100% of Go DTO fixtures validate against the frontend zod schemas | `bun test web/test/contracts` (§26.4) |
| Idle memory, 1 paired session | < 80 MiB RSS | `ps -o rss` after 10 minutes idle |
| Cold start to `/health` 200 | < 1.5 s (migrations already applied) | `time` script |
| Docker image | < 160 MB compressed | `docker image ls` |
| Binary | < 40 MB (`-trimpath -ldflags "-s -w"`) | `ls -l` |
| Go test suite | green, race detector on | `go test -race ./...` |

---

## 2. Working with the reference code

### 2.1 Set up the references

Clone both references **next to** zappaz-go, never inside it:

```bash
cd ..   # the directory that contains zappaz-go
git clone https://github.com/benalexb/zappaz-lite.git
git -C zappaz-lite checkout 3eaffca3f00afcfd796990790b6b2d0b76b1b13a
git clone https://github.com/tulir/whatsmeow.git
git -C whatsmeow checkout 189ca997a8a88e0ae1b8849164a953993a8053ea
```

Treat both as **read-only**. Read the TS file named in each section before you implement it. Appendix A maps every TS file to its Go home.

### 2.2 How to read the TS code

- `server/src/modules/<area>/{route,schema,controller,service}.ts`: route, guard order, zod input schema, response shape and business rules. Zod schemas are the **validation contract**: match bounds, defaults, strictness and custom messages.
- `server/src/lib/*.ts`: domain logic (chat store, identity, normalizer, media, outbound policy and so on).
- `server/src/realtime/*.ts`: the Socket.IO protocol that §11 replaces.
- `server/prisma/schema.prisma` plus `migrations/20261109222113_init`: the data model that §7 rewrites.
- `src/lib/chat/schemas.ts` and `src/lib/realtime-schemas.ts` in the frontend: the **DTO contract** the Go API must satisfy byte-for-byte (§26.4 enforces this).
- `test/**`: behavioural tests. When a rule is ambiguous, the test is the tie-breaker. Port the cases, not the code.
- `docs/*.md` (Portuguese): user documentation. Update the copies in zappaz-go when behaviour changes (§24.7).

### 2.3 Carry-over code rules (from TS `AGENTS.md`)

Create `AGENTS.md` at the zappaz-go root with these rules, translated to Go terms, and follow them:

1. KISS, DRY and YAGNI. No speculative abstractions, plugin systems or configuration nobody asked for.
2. Explicit types at every boundary. Validate all external input (HTTP, WebSocket, webhooks, env, WhatsApp payloads) at the edge. No `any`/`interface{}` in public signatures except where a library forces it (protobuf `any`, JSON passthrough).
3. Never swallow errors. Wrap with `%w` and context, handle them explicitly, and log at one place. No fallbacks that hide real failures.
4. No legacy compatibility. The app is unpublished: when a contract changes, update producers, consumers, tests and docs together and delete the old path.
5. Tests for every behaviour you implement: success, failure and edge cases. Do not claim a check passed without running it.
6. Do not add a dependency when the standard library, or one already in §5, does the job.
7. Comments explain *why*, not *what*.
8. Keep user-facing strings in pt-BR, verbatim from TS. (Superseded by §29.7 entry 56; the current rule is in `AGENTS.md`.)

### 2.4 Run the reference server when you need a capture

Most TS responses you need are already captured in `docs/reference/` (OpenAPI, MCP tool lists, auth and session bodies, headers). When a section asks you to confirm a body or header that is not captured, run zappaz-lite locally against a throwaway database. You never need to pair WhatsApp with it.

```bash
make dev-db                                   # PostgreSQL 17 from zappaz-go (§25.4)
docker compose -f docker/docker-compose.dev.yml exec postgres createdb -U postgres zappaz_lite_ref
cd ../zappaz-lite
bun install --frozen-lockfile
export DATABASE_URL=postgresql://postgres:postgres@localhost:5432/zappaz_lite_ref \
       CLIENT_SECRET=$(openssl rand -hex 32) NODE_ENV=development PORT=3901 \
       APP_URL=http://localhost:3901 ADMIN_EMAIL=admin@example.com ADMIN_PASSWORD=reference-admin-1
bun run db:generate && bun run db:migrate:deploy
bun --no-env-file --tsconfig-override ./server/tsconfig.json server/src/app.ts
```

Sign in with `curl -c jar -H 'Origin: http://localhost:3901' -H 'Content-Type: application/json' -d '{"email":"admin@example.com","password":"reference-admin-1"}' http://localhost:3901/api/auth/sign-in/email`, then reuse the cookie jar. Add what you capture to `docs/reference/http-captures.md`, with API keys, cookies and other secrets replaced by placeholders. Drop the database when done.

---

## 3. Architecture overview

```
                 ┌─────────────────────────── zappaz (one process) ────────────────────────────┐
 Browser (SPA) ──┤ HTTP :3001                                                                  │
 SDK / bots   ──┤   chi router ─ middleware (headers, limits, CORS, rate, auth)                 │
 MCP clients  ──┤   ├─ /api/auth/*   auth handlers ──────────────┐                              │
                 │   ├─ /api/v1/*, /admin/*  REST handlers ──────┤                              │
                 │   ├─ /api/ws      realtime hub ◄── event bus ◄┤◄── chat store ◄── wa engine ─┼── WhatsApp
                 │   ├─ /mcp         MCP (stateless)  ───────────┤                    │          │   (whatsmeow,
                 │   ├─ /docs, /openapi.json                     │                    ▼          │    one client
                 │   └─ /*           embedded SPA                │              webhook dispatcher│    per session)
                 │                                               ▼                    │          │
                 │                                    PostgreSQL (app tables +        └─────────►┼── webhook URLs
                 │                                    whatsmeow_* tables)                         │
                 │   jobs (tickers): retention, media cleanup, log retention, avatars             │
                 └──────────────────────────────────────────────────────────────────────────────┘
```

**Data flow for an inbound WhatsApp message** (the hot path):

1. whatsmeow decrypts and dispatches `*events.Message` to the session's handler (one goroutine per client; whatsmeow serializes handler calls).
2. The handler normalizes the message (§13), persists it in **one transaction under the per-session advisory lock** (§14), and commits.
3. After commit, the handler publishes a `ChatChange` on the event bus (§10) and enqueues webhook jobs (§17). It never blocks on network I/O.
4. The realtime publisher loads the DTO snapshot once and fans out to subscribed sockets (§11.8).
5. With `SynchronousAck = true`, whatsmeow acks the message only after the handler returns, so a crash before commit means WhatsApp redelivers.

**Concurrency rules** (apply them everywhere):

- Every long-lived goroutine takes a `context.Context` and stops when it is cancelled. `internal/app` owns the root context and shuts down in reverse start order (§8.12).
- No unbounded queues. Every queue has a capacity and a documented overflow policy.
- Work that touches untrusted bytes (media, images, ffmpeg) runs under a global semaphore. Overflow returns 429 `RATE_LIMITED` "Resource capacity exceeded; retry later" instead of queueing.
- One mutex per session runtime guards its mutable state. Never hold it while calling whatsmeow or doing I/O.

---

## 4. Repository layout

```
zappaz-go/
├── AGENTS.md                      # rules from §2.3
├── README.md                      # English product readme (port of TS README, updated for Go)
├── LICENSE                        # MIT; keep the "Copyright (c) 2026 Zappaz" notice from zappaz-lite
├── go.mod / go.sum
├── Makefile                       # dev, build, test, lint, generate, docker targets (§25)
├── sqlc.yaml
├── .golangci.yml
├── .env.example
├── cmd/zappaz/main.go             # subcommands: serve (default), migrate, create-admin, healthcheck, version (§25.1)
├── internal/
│   ├── ai/                        # accounts of users at AI providers, and the requests to them (§9.9)
│   ├── app/                       # dependency wiring, start/stop, graceful shutdown
│   ├── config/                    # env parsing + validation (§6)
│   ├── logging/                   # slog setup, redaction, sanitizer, whatsmeow adapter (§23)
│   ├── apperr/                    # AppError, codes, constructors (Appendix B)
│   ├── validate/                  # tiny validation helpers producing zod-like issues (§8.4)
│   ├── jsutil/                    # JS-compatible string helpers: UTF-16 length/truncate, trim, \s class, encodeURIComponent (§13.1)
│   ├── pgtext/                    # replaces what PostgreSQL refuses in text from WhatsApp: NUL and invalid UTF-8 (§14.2)
│   ├── buildinfo/                 # Version and Commit, set with -ldflags -X (§25.2)
│   ├── clock/                     # Now(): UTC, truncated to the millisecond; tests swap it with clock.Set(t, fn) (§7.1, §26.1)
│   ├── db/                        # pgx pool, Tx helper, advisory locks, pg error mapping
│   │   ├── migrations/            # goose SQL, embedded (§7)
│   │   ├── queries/               # sqlc .sql inputs
│   │   └── dbq/                   # sqlc output (generated, committed, never hand-edited)
│   ├── httpapi/                   # router assembly, JSON helpers, error writer
│   │   └── middleware/            # security headers, private response, limits, CORS, rate limit, client IP, access log, recover
│   ├── auth/                      # users, passwords, cookie sessions, API keys, /api/auth/*, guards, admin bootstrap
│   ├── events/                    # typed in-process pub/sub (§10)
│   ├── realtime/                  # WebSocket hub, protocol, budgets, subscriptions, publisher (§11)
│   ├── wa/                        # whatsmeow engine: manager, session runtime, handlers, history, send, media download (§12)
│   │   └── normalize/             # proto → NormalizedMessage, interactive, poll, vcard, thumbnails, webhook payload builders (§13, §17.6)
│   ├── chat/                      # chat persistence rules, identity, DTOs, cursors, chat REST handlers (§14)
│   ├── sessions/                  # session CRUD, public DTO, send history, handlers
│   ├── waapi/                     # REST handlers for WhatsApp actions: send/query/edit/delete/media, groups, privacy, profile
│   ├── media/                     # storage drivers, retrieval, locks, ranges, thumbnails, ffmpeg, sniffing, cleanup (§16)
│   ├── limits/                    # non-blocking and blocking semaphores: outbound, media processing, webhook delivery (§16.8)
│   ├── outbound/                  # SSRF-safe HTTP client, URL policy, media source decoding, link preview, geocoding (§18)
│   ├── webhooks/                  # session + global webhooks: CRUD, dispatcher, logs, retry (§17)
│   ├── mcpserver/                 # MCP tools (§20)
│   ├── openapi/                   # embedded openapi.json + Scalar page (§21)
│   ├── jobs/                      # periodic tasks (§22)
│   ├── web/                       # go:embed all:dist + SPA handler (§8.10)
│   │   └── dist/.gitkeep          # Vite writes here; .gitkeep keeps the embed valid
│   └── testutil/                  # testdb, fakes, fixtures helpers
├── web/                           # React SPA moved from zappaz-lite root (§24)
│   ├── package.json, bun.lock, vite.config.ts, index.html, tsconfig*.json, biome.json, components.json
│   ├── public/  src/  shared/
│   └── test/                      # frontend-only tests + contract tests
├── docs/                          # docs ported from TS and updated; plus this plan
├── docker/                        # Dockerfile, docker-compose.dev.yml, docker-compose.prod.yml, .env examples
├── tools/ts-golden/               # Bun scripts that run zappaz-lite code to produce golden fixtures (§26.5); never shipped
├── tools/bench/                   # comparison with zappaz-lite (docs/benchmarks/README.md); never shipped
├── .github/workflows/ci.yml       # §25.5
└── testdata/contracts/            # golden DTO JSON written by Go tests, validated by the frontend zod schemas
```

Rules:

- Domain packages own their HTTP handlers (`chat/handlers.go`, `sessions/handlers.go`...). `httpapi` only assembles routes and holds shared helpers.
- No package imports `httpapi` except `app`. Dependency direction: `app → {handlers in domain packages} → {services} → {db, events, wa, media, outbound}`. `wa` depends on `chat` (to persist) through a narrow interface defined in `wa` (for example `MessageSink`), so `wa` can be tested with a fake.
- `internal/` everywhere: this is an application, not a library.

---

## 5. Technology stack and pinned dependencies

| Concern | Choice | Version | Why |
|---|---|---|---|
| Language | Go | `go 1.26.0` in go.mod, `toolchain go1.27.5` | Matches whatsmeow's requirement |
| WhatsApp | `go.mau.fi/whatsmeow` | `v0.0.0-20261130232652-189ca997a8a8` | The point of the rewrite |
| WhatsApp, storage | `go.mau.fi/util/dbutil`, `go.mau.fi/libsignal` | those of whatsmeow (`v0.11.1`, `v0.2.3`) | One transaction with whatsmeow's own queries, and its session records (§12.4) |
| Postgres driver | `github.com/jackc/pgx/v5` (+ `pgxpool`, `stdlib`) | `v5.13.0` | Fast, native; `stdlib.OpenDBFromPool` gives whatsmeow a `*sql.DB` on the **same pool** |
| SQL codegen | `sqlc` (dev tool, `pgx/v5` driver) | `v1.31.1` | Type-safe queries, no ORM |
| Migrations | `github.com/pressly/goose/v3` (Provider API, embedded FS) | `v3.30.2` | Small; SQL files; programmatic `Up` at startup |
| Router | `github.com/go-chi/chi/v5` | `v5.5.0` | Per-route middleware stacks, custom JSON 404/405 |
| WebSocket | `github.com/coder/websocket` (+ `wsjson`) | `v1.8.17` | Already a whatsmeow dependency; context-native |
| MCP | `github.com/modelcontextprotocol/go-sdk/mcp` | `v1.9.1` | Official SDK; Streamable HTTP with `Stateless: true` |
| S3 | `github.com/minio/minio-go/v7` | `v7.4.1` | One module, S3-compatible, path-style support |
| MIME sniffing | `github.com/gabriel-vasile/mimetype` | `v1.4.16` | Pure Go, wide coverage, like TS `file-type` |
| QR codes | `github.com/skip2/go-qrcode` | `v0.0.0-20200617195104-da1b6568686e` | Bitmap access for exact margin and scale |
| Images | stdlib `image/{jpeg,png,gif}` + `golang.org/x/image` (`draw`, `webp`) | `v0.49.0` | Thumbnails without cgo |
| Text | `golang.org/x/text` (`unicode/norm`, `encoding/charmap`) | `v0.45.0` | Message search and text files in MCP (§20.3). whatsmeow and pgx already needed it |
| HTML parsing | `golang.org/x/net/html` | already transitive (`v0.62.0+`) | Link previews |
| Passwords | `golang.org/x/crypto/argon2` | already transitive (`v0.62.0`) | argon2id |
| UUIDs | `github.com/google/uuid` | already transitive (`v1.6.0`) | |
| Protobuf | `google.golang.org/protobuf` | already transitive (`v1.36.12`) | `proto`, `protojson` |
| Concurrency helpers | `golang.org/x/sync` (`singleflight`, `errgroup`) | already transitive (`v0.25.0`) | De-duplicated avatar refreshes; parallel upload + metadata |
| Logging | stdlib `log/slog` | n/a | JSON handler + redaction |
| Tests | stdlib `testing`, `net/http/httptest`, `github.com/google/go-cmp` | `v0.7.0` | No assertion frameworks |
| Frontend | unchanged toolchain: Bun 1.5.x, Vite 8, React 19 | as in TS `package.json` | §24 |
| UI translation | `i18next` + `react-i18next` | `v27.2.16` + `v18.0.4` | Three UI languages (§29.7 entry 56); plain function calls, so no build step in tests, and no `eval` under the CSP |
| Media tools | `ffmpeg` and `ffprobe` binaries at runtime | distro package | Voice conversion, durations, video thumbnails |
| PDF text | `pdftotext` and `pdfinfo` binaries at runtime (`poppler-utils`, and `poppler-data` for Chinese, Japanese and Korean) | distro package | The text of a PDF over MCP (§20.3), in a process of its own |

**Do not add** an ORM, a DI framework, a logging framework, a validation framework, viper/cobra, testify, gorilla/*, a cron library, a Redis client or a second HTTP router. If you believe one is needed, write the reason in `docs/DECISIONS.md` first.

`go.mod` starts as:

```go
module github.com/benalexb/zappaz-go

go 1.26.0

toolchain go1.27.5
```

Install pinned versions with `go get <module>@<version>`, then `go mod tidy`.

---

## 6. Configuration

Reference: `server/src/config-schema.ts`, `server/src/config.ts`, `server/src/lib/app-url.ts`, `.env.example`, `docker/.env.*.example`.

### 6.1 Rules

- `internal/config` parses `os.Environ()` once at startup into an immutable `config.Config` struct. Nothing else reads env vars.
- Load a `.env` file from the working directory **only in development** (`APP_ENV` unset or `development`), with a ~40-line parser in `internal/config/dotenv.go` (`KEY=VALUE`, `#` comments, optional single or double quotes, no interpolation). Real env vars win over `.env` values. Do not add a dotenv dependency.
- Collect **all** validation problems, then fail with one error: `Invalid environment configuration: KEY: message; KEY2: message`. **Never** include a value in an error or log, because values may be credentials.
- Empty strings count as unset for every optional variable (TS `optionalString` behaviour).
- Booleans accept exactly `true` or `false`. Anything else is an error: `Must be true or false`.

### 6.2 Variables

| Variable | Default | Validation | Notes |
|---|---|---|---|
| `DATABASE_URL` | required | URL with scheme `postgres://` or `postgresql://`; message `Must be a PostgreSQL URL` | Shared by app tables and whatsmeow tables |
| `APP_ENV` | `development` | `development`, `test` or `production` | Replaces `NODE_ENV` (§29) |
| `CLIENT_SECRET` | required | min length 1. In production also: length ≥ 32, at least 10 distinct characters, and must not match `(?i)change.?me\|replace.?me\|your.?secret\|example\|password\|fixture`. Message: `Use a random production secret of at least 32 characters, not a placeholder` | HMAC key for cursors (§14.6) and cookie signatures (§9.2) |
| `APP_URL` | `http://localhost:5173` outside production; **required** in production (`APP_URL is required in production`) | Must match `^https?://[^/?#\\\s]+/?$` (case-insensitive) and parse to an origin with no user info, path `/` only, no query, no fragment: `APP_URL must be an HTTP origin without path or credentials`. Production requires `https`: `APP_URL must use HTTPS in production` | Normalized to its origin (scheme, lower-case host, port only when non-default) |
| `PORT` | `3001` | `^[1-9]\d*$`, 1–65535 | |
| `TRUST_PROXY` | `false` | boolean | Enables `X-Real-IP` (§8.6) |
| `MEDIA_MAX_FILE_SIZE_MB` | `25` | `^[1-9]\d*$` and ≤ 1024: `Must be a positive integer of MiB within the supported request buffer size` | TS bound was a Node buffer limit; Go uses 1024 (§29) |
| `SESSION_QUOTA_PER_USER` | `20` | `^[1-9]\d*$` and ≤ 9007199254740991: `Must be a positive integer` | Sessions one user can have, administrators included (§14.10) |
| `MESSAGE_RETENTION_DAYS` | `90` | `off` or `^[1-9]\d*$` such that `now - days` is a valid date (≤ 2,932,896 days is safe; reject larger): `Must be a positive integer of days within the supported date range or off` | `off` → nil (no pruning) |
| `WEBHOOK_LOG_RETENTION_DAYS` | `1` | same as above | |
| `ADMIN_EMAIL` | unset | valid email, lower-cased | Used only by admin bootstrap (§9.7) |
| `ADMIN_PASSWORD` | unset | 8–128 characters | |
| `ADMIN_RESET_PASSWORD` | `false` | boolean; when true, both `ADMIN_EMAIL` and `ADMIN_PASSWORD` are required: `Required for administrator password reset` | |
| `MEDIA_STORAGE_ENABLED` | `false` | boolean | |
| `MEDIA_STORAGE_DRIVER` | `fs` | `fs` or `s3` | |
| `MEDIA_STORAGE_PATH` | `./storage/media` | non-empty | fs driver root |
| `S3_BUCKET`, `S3_REGION`, `S3_ACCESS_KEY_ID`, `S3_SECRET_ACCESS_KEY` | unset | required when storage is enabled with driver `s3`: `Required when S3 persistence is enabled` | |
| `S3_ENDPOINT` | unset | absolute URL | Custom S3-compatible endpoint |
| `S3_FORCE_PATH_STYLE` | `false` | boolean | `minio.BucketLookupPath` when true, `BucketLookupDNS` otherwise |
| `S3_SUPPORTS_ACL` | `false` | boolean | When true, send `x-amz-acl: private` on PUT |

Do not port `MASTERPASS`: it belonged to the Drizzle Gateway dev container, which zappaz-go does not use.

### 6.3 Derived values

Compute these once in `config.Load` and expose them as fields:

| Field | Formula | Used by |
|---|---|---|
| `IsProduction` | `APP_ENV == "production"` | cookies, CSP, origins, logging |
| `AppURL` | normalized origin | CSP, origins, MCP docs |
| `AllowedOrigins` | production: `[AppURL]`. Otherwise the de-duplicated list `[AppURL, http://localhost:3001, http://localhost:5173, http://127.0.0.1:3001, http://127.0.0.1:5173]` | CORS, origin checks, WebSocket |
| `MediaMaxFileSizeBytes` | `MB × 1,048,576` | uploads, downloads, encoders |
| `MediaMaxBase64Chars` | `4 × ceil(MediaMaxFileSizeBytes / 3)` | base64 inputs |
| `MediaMultipartBodyBytes` | `(MB + 1) × 1,048,576` | multipart chat uploads |
| `MediaRequestBodyBytes` | `MediaMaxBase64Chars + 1,048,576` | global request body cap (§8.5) |
| `LogLevel` | `info` in production, `debug` otherwise | §23 |

### 6.4 Example files

Port `.env.example` (development), `docker/.env.compose.example` and `docker/.env.dockerfile.example` (production) with the same comments (in English, §29.7 entry 56), renaming `NODE_ENV` to `APP_ENV` and dropping `MASTERPASS` and every Prisma reference.

---

## 7. Database

Reference: `server/prisma/schema.prisma`, `server/prisma/migrations/20261109222113_init/migration.sql`, `server/prisma/erd.md`, and every `$transaction` and `$executeRaw` call in TS.

### 7.1 Principles

- **PostgreSQL 16 or newer.** One database holds the app tables (goose migrations) and the whatsmeow tables (`whatsmeow_*`, created by `sqlstore.Container.Upgrade`). Do not prefix or schema-separate them.
- **Naming:** snake_case plural table names, snake_case columns. JSON keys in API responses stay camelCase as in TS; the mapping lives in DTO code, never in SQL aliases.
- **IDs:** `text` columns holding UUID strings generated in Go with `uuid.NewV7()` (time-ordered, which keeps B-tree inserts local). Path parameters are arbitrary strings, so `text` avoids cast errors on bad input: an unknown id is simply "not found". Never use DB-side id defaults.
- **Timestamps:** `timestamptz(3)`. JavaScript `Date` has millisecond precision and the DTOs compare and encode timestamps, so **every `time.Time` created in Go is UTC and truncated to the millisecond** through one helper, `clock.Now()`. Never call `time.Now()` directly in domain code (lint rule, §25.4). JSON timestamps are always formatted like JS `toISOString()`: `2006-01-02T15:04:05.000Z`.
- **JSON:** `jsonb`.
- **Enums:** `text` with `CHECK` constraints. Simpler with sqlc than Postgres enums.
- **`updated_at`:** set explicitly in every `UPDATE` query (`updated_at = $now`). No triggers except the last-admin guard (§7.4).
- **Access:** all SQL lives in `internal/db/queries/*.sql` and is generated by sqlc into `internal/db/dbq`. Dynamic filters (list endpoints) use sqlc's nullable-parameter pattern (`(sqlc.narg('x')::text IS NULL OR col = sqlc.narg('x'))`). For the few genuinely dynamic queries (chat search with optional filters and keyset cursors) a small hand-written query builder in the owning package is acceptable, with a test for every branch.

### 7.2 Schema (migration `00001_init.sql`)

Write this as `internal/db/migrations/00001_init.sql` with `-- +goose Up` / `-- +goose Down` (Down drops everything in reverse order) and `-- +goose StatementBegin/End` around the PL/pgSQL function. Column-for-column mapping from Prisma is listed after the SQL. A later migration, `00004_history_batches.sql`, adds `wa_history_batches`, the queue of the history sync (§12.10).

```sql
-- +goose Up
CREATE TABLE users (
  id            text PRIMARY KEY,
  email         text NOT NULL,                       -- always lower-case
  first_name    text NOT NULL,
  last_name     text NOT NULL,
  phone         text,
  role          text NOT NULL DEFAULT 'USER' CHECK (role IN ('ADMIN', 'USER')),
  banned        boolean NOT NULL DEFAULT false,
  password_hash text NOT NULL,                       -- PHC-format argon2id (§9.2)
  created_at    timestamptz(3) NOT NULL DEFAULT now(),
  updated_at    timestamptz(3) NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_email_key ON users (email);
CREATE INDEX users_role_idx ON users (role);

CREATE TABLE auth_sessions (
  id          text PRIMARY KEY,
  token_hash  bytea NOT NULL,                        -- sha256(raw token)
  user_id     text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  expires_at  timestamptz(3) NOT NULL,
  ip_address  text,
  user_agent  text,
  created_at  timestamptz(3) NOT NULL DEFAULT now(),
  updated_at  timestamptz(3) NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX auth_sessions_token_hash_key ON auth_sessions (token_hash);
CREATE INDEX auth_sessions_user_id_idx ON auth_sessions (user_id);
CREATE INDEX auth_sessions_expires_at_idx ON auth_sessions (expires_at);

CREATE TABLE api_keys (
  id                   text PRIMARY KEY,
  user_id              text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  name                 text NOT NULL,
  start                text NOT NULL,                -- first 12 characters of the plaintext key
  prefix               text NOT NULL DEFAULT 'zappaz_',
  key_hash             text NOT NULL,                -- base64url(sha256(plaintext)), no padding
  enabled              boolean NOT NULL DEFAULT true,
  scope                text NOT NULL CHECK (scope IN ('global', 'session')),
  scope_session_id     text,                         -- no FK: a key outlives its session (the UI shows it as unavailable)
  rate_limit_window_ms integer NOT NULL DEFAULT 60000,
  rate_limit_max       integer NOT NULL DEFAULT 120,
  request_count        integer NOT NULL DEFAULT 0,
  last_request         timestamptz(3),
  expires_at           timestamptz(3),
  created_at           timestamptz(3) NOT NULL DEFAULT now(),
  updated_at           timestamptz(3) NOT NULL DEFAULT now(),
  CHECK ((scope = 'session') = (scope_session_id IS NOT NULL))
);
CREATE UNIQUE INDEX api_keys_key_hash_key ON api_keys (key_hash);
CREATE INDEX api_keys_user_id_idx ON api_keys (user_id);

CREATE TABLE wa_sessions (
  id                  text PRIMARY KEY,
  user_id             text REFERENCES users (id) ON DELETE RESTRICT,
  status              text,                          -- 'connecting' | 'open' | 'close' | NULL
  jid                 text,                          -- normalized user JID, e.g. 5511999999999@s.whatsapp.net
  device_jid          text,                          -- full AD JID used to load the whatsmeow device; never exposed
  enabled             boolean NOT NULL DEFAULT true,
  archived            boolean NOT NULL DEFAULT false,
  display_name        text,
  profile_picture_url text,
  connected_at        timestamptz(3),
  disconnected_at     timestamptz(3),
  created_at          timestamptz(3) NOT NULL DEFAULT now(),
  updated_at          timestamptz(3) NOT NULL DEFAULT now()
);
CREATE INDEX wa_sessions_user_id_idx ON wa_sessions (user_id);
CREATE INDEX wa_sessions_user_archived_name_idx ON wa_sessions (user_id, archived, display_name);
CREATE INDEX wa_sessions_archived_name_idx ON wa_sessions (archived, display_name);
CREATE INDEX wa_sessions_status_idx ON wa_sessions (status, archived, enabled, connected_at);
CREATE UNIQUE INDEX wa_sessions_device_jid_key ON wa_sessions (device_jid) WHERE device_jid IS NOT NULL;

CREATE TABLE wa_configs (
  session_id             text PRIMARY KEY REFERENCES wa_sessions (id) ON DELETE CASCADE,
  sync_full_history      boolean NOT NULL DEFAULT false,
  mark_online_on_connect boolean NOT NULL DEFAULT false,
  ignore_groups          boolean NOT NULL DEFAULT false,
  client_connection_name text,
  reject_calls           boolean NOT NULL DEFAULT false,
  message_on_call        text,
  signature_enabled      boolean NOT NULL DEFAULT false,
  signature_name         text NOT NULL DEFAULT '',
  created_at             timestamptz(3) NOT NULL DEFAULT now(),
  updated_at             timestamptz(3) NOT NULL DEFAULT now()
);

CREATE TABLE wa_send_message_history (
  id            text PRIMARY KEY,
  session_id    text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  recipient_jid text NOT NULL,
  type          text CHECK (type IN ('text','image','video','audio','document','location','contact')),
  created_at    timestamptz(3) NOT NULL DEFAULT now(),
  updated_at    timestamptz(3) NOT NULL DEFAULT now()
);
CREATE INDEX wa_send_history_session_created_idx ON wa_send_message_history (session_id, created_at DESC);

CREATE TABLE wa_contacts (
  id                text PRIMARY KEY,
  session_id        text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  jid               text NOT NULL,
  phone_number      text,
  lid               text,
  name              text,
  push_name         text,
  local_name        text,
  is_saved          boolean NOT NULL DEFAULT false,
  email             text,
  annotations       text,
  avatar_url        text,
  avatar_checked_at timestamptz(3),
  revision          integer NOT NULL DEFAULT 1,
  created_at        timestamptz(3) NOT NULL DEFAULT now(),
  updated_at        timestamptz(3) NOT NULL DEFAULT now(),
  UNIQUE (session_id, jid),
  UNIQUE (session_id, phone_number),
  UNIQUE (session_id, lid),
  UNIQUE (session_id, id)
);
CREATE INDEX wa_contacts_session_name_idx ON wa_contacts (session_id, name, id);
CREATE INDEX wa_contacts_session_saved_local_idx ON wa_contacts (session_id, is_saved, local_name, id);

CREATE TABLE wa_conversations (
  id                   text PRIMARY KEY,
  session_id           text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  contact_id           text,
  jid                  text NOT NULL,
  is_group             boolean NOT NULL DEFAULT false,
  last_message_id      text,
  last_activity_at     timestamptz(3),
  unread_count         integer NOT NULL DEFAULT 0,
  last_read_message_id text,
  last_read_order_at   timestamptz(3),
  revision             integer NOT NULL DEFAULT 1,
  created_at           timestamptz(3) NOT NULL DEFAULT now(),
  updated_at           timestamptz(3) NOT NULL DEFAULT now(),
  UNIQUE (session_id, jid),
  UNIQUE (session_id, id),
  FOREIGN KEY (session_id, contact_id) REFERENCES wa_contacts (session_id, id) ON DELETE NO ACTION
);
CREATE INDEX wa_conversations_list_idx ON wa_conversations (session_id, is_group, last_activity_at DESC NULLS LAST, id DESC);
CREATE INDEX wa_conversations_contact_idx ON wa_conversations (session_id, contact_id);

CREATE TABLE wa_messages (
  id                text PRIMARY KEY,
  session_id        text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  conversation_id   text NOT NULL,
  message_id        text NOT NULL,                   -- WhatsApp message id
  from_me           boolean NOT NULL DEFAULT false,
  sender_jid        text,
  sender_name       text,
  type              text NOT NULL DEFAULT 'unknown',
  text              text,
  has_link          boolean NOT NULL DEFAULT false,
  sent_at           timestamptz(3),
  order_at          timestamptz(3) NOT NULL DEFAULT now(),
  revision          integer NOT NULL DEFAULT 1,
  edited_at         timestamptz(3),
  deleted_at        timestamptz(3),
  client_request_id text,
  status            integer,
  content           jsonb NOT NULL DEFAULT '{}',
  raw_content       jsonb NOT NULL,
  created_at        timestamptz(3) NOT NULL DEFAULT now(),
  updated_at        timestamptz(3) NOT NULL DEFAULT now(),
  UNIQUE (session_id, conversation_id, message_id),
  UNIQUE (session_id, conversation_id, id),
  FOREIGN KEY (session_id, conversation_id) REFERENCES wa_conversations (session_id, id) ON DELETE CASCADE
);
CREATE INDEX wa_messages_session_message_idx ON wa_messages (session_id, message_id);
CREATE INDEX wa_messages_session_order_idx ON wa_messages (session_id, order_at, id);
CREATE INDEX wa_messages_conversation_order_idx ON wa_messages (session_id, conversation_id, order_at, id);
CREATE INDEX wa_messages_link_order_idx ON wa_messages (session_id, has_link, order_at, id);
CREATE INDEX wa_messages_type_order_idx ON wa_messages (session_id, type, order_at, id);
CREATE INDEX wa_messages_created_idx ON wa_messages (created_at);

CREATE TABLE wa_message_media (
  id                  text PRIMARY KEY,
  session_id          text NOT NULL,
  conversation_id     text NOT NULL,
  message_id          text NOT NULL,                 -- wa_messages.id (row id, not the WhatsApp id)
  kind                text NOT NULL,
  mime_type           text,
  file_name           text,
  size                double precision,
  duration            double precision,
  width               integer,
  height              integer,
  voice               boolean NOT NULL DEFAULT false,
  thumbnail_base64    text,
  thumbnail_mime_type text,
  thumbnail_width     integer,
  thumbnail_height    integer,
  storage             text,                          -- 'local' | 's3' | NULL
  key                 text,
  persisted_at        timestamptz(3),
  storage_status      text NOT NULL DEFAULT 'not_saved',
  revision            integer NOT NULL DEFAULT 1,
  created_at          timestamptz(3) NOT NULL DEFAULT now(),
  updated_at          timestamptz(3) NOT NULL DEFAULT now(),
  UNIQUE (message_id),
  UNIQUE (storage, key),
  UNIQUE (session_id, conversation_id, message_id),
  FOREIGN KEY (session_id, conversation_id, message_id)
    REFERENCES wa_messages (session_id, conversation_id, id) ON DELETE CASCADE,
  FOREIGN KEY (session_id, conversation_id)
    REFERENCES wa_conversations (session_id, id) ON DELETE CASCADE
);
CREATE INDEX wa_message_media_conversation_idx ON wa_message_media (session_id, conversation_id, created_at, id);

CREATE TABLE wa_conversation_deletions (            -- content-free receipt; no FK on purpose
  conversation_id  text PRIMARY KEY,
  session_id       text NOT NULL,
  jid              text NOT NULL,
  deleted_at       timestamptz(3) NOT NULL DEFAULT now(),
  history_before   timestamptz(3) NOT NULL,
  storages         text[] NOT NULL DEFAULT '{}',
  files_deleted_at timestamptz(3)
);
CREATE INDEX wa_conversation_deletions_session_idx ON wa_conversation_deletions (session_id, jid, deleted_at);
CREATE INDEX wa_conversation_deletions_files_idx ON wa_conversation_deletions (files_deleted_at);

CREATE TABLE wa_quick_messages (
  id         text PRIMARY KEY,
  session_id text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  name       text NOT NULL,
  command    text NOT NULL,
  message    text NOT NULL,
  created_at timestamptz(3) NOT NULL DEFAULT now(),
  updated_at timestamptz(3) NOT NULL DEFAULT now(),
  UNIQUE (session_id, command)
);

CREATE TABLE wa_conversation_labels (
  id          text PRIMARY KEY,
  session_id  text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  name        text NOT NULL,
  description text NOT NULL,
  color       text NOT NULL,
  UNIQUE (session_id, name),
  UNIQUE (session_id, id)
);

CREATE TABLE wa_conversation_label_links (
  session_id      text NOT NULL,
  conversation_id text NOT NULL,
  label_id        text NOT NULL,
  PRIMARY KEY (session_id, conversation_id, label_id),
  FOREIGN KEY (session_id, conversation_id) REFERENCES wa_conversations (session_id, id) ON DELETE CASCADE,
  FOREIGN KEY (session_id, label_id) REFERENCES wa_conversation_labels (session_id, id) ON DELETE CASCADE
);
CREATE INDEX wa_label_links_label_idx ON wa_conversation_label_links (session_id, label_id, conversation_id);

CREATE TABLE webhooks (
  id            text PRIMARY KEY,
  wa_session_id text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  url           text NOT NULL,
  display_name  text,
  enabled       boolean NOT NULL,
  events        jsonb NOT NULL,                      -- {"<event>": bool, ...} with all 26 keys
  headers       jsonb NOT NULL,                      -- includes X-Zappaz-Webhook-Secret when set
  created_at    timestamptz(3) NOT NULL DEFAULT now()
);
CREATE INDEX webhooks_session_idx ON webhooks (wa_session_id);

CREATE TABLE webhook_logs (
  id                   text PRIMARY KEY,
  webhook_id           text NOT NULL REFERENCES webhooks (id) ON DELETE CASCADE,
  parent_log_id        text REFERENCES webhook_logs (id) ON DELETE SET NULL,
  session_id           text,
  event                text,
  url                  text,
  webhook_display_name text,
  response             jsonb NOT NULL,              -- {"status": int|null, "data": null, "headers": {...}|null}
  payload              jsonb,
  message_id           text,
  created_at           timestamptz(3) NOT NULL DEFAULT now()
);
CREATE INDEX webhook_logs_webhook_event_idx ON webhook_logs (webhook_id, event, created_at DESC);
CREATE INDEX webhook_logs_webhook_created_idx ON webhook_logs (webhook_id, created_at DESC);
CREATE INDEX webhook_logs_session_idx ON webhook_logs (session_id);
CREATE INDEX webhook_logs_created_idx ON webhook_logs (created_at);
CREATE INDEX webhook_logs_parent_idx ON webhook_logs (parent_log_id);

CREATE TABLE global_webhooks (
  id         text PRIMARY KEY,
  url        text NOT NULL,
  enabled    boolean NOT NULL,
  events     jsonb NOT NULL,
  headers    jsonb NOT NULL,
  created_at timestamptz(3) NOT NULL DEFAULT now()
);

-- Serialize removal/demotion of administrators. Copied from TS with renamed table/columns.
-- +goose StatementBegin
CREATE FUNCTION protect_last_admin() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.role <> 'ADMIN' OR OLD.banned THEN
    IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
    RETURN NEW;
  END IF;
  IF TG_OP = 'UPDATE' AND NEW.role = 'ADMIN' AND NOT NEW.banned THEN
    RETURN NEW;
  END IF;
  PERFORM pg_advisory_xact_lock(hashtextextended('zappaz:last-admin', 0));
  IF NOT EXISTS (SELECT 1 FROM users WHERE role = 'ADMIN' AND NOT banned AND id <> OLD.id) THEN
    RAISE EXCEPTION 'Cannot remove the last administrator'
      USING ERRCODE = '23514', CONSTRAINT = 'users_last_admin';
  END IF;
  IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
  RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER users_protect_last_admin
BEFORE UPDATE OF role, banned OR DELETE ON users
FOR EACH ROW EXECUTE FUNCTION protect_last_admin();
```

**Dropped from Prisma (on purpose):** `Account` (the password moves to `users.password_hash`), `Verification`, `BaileysAuthState` (whatsmeow `sqlstore` replaces it), `User.emailVerified/image/banReason/banExpires`, `AuthSession.impersonatedBy`, `Apikey.configId/refill*/remaining/rateLimitEnabled/permissions/metadata` (scope columns replace the last two), `WebhookLog.waSessionId` (never written in TS). `WaConfig.id` becomes `session_id` as primary key.

**Kept on purpose:** the `revision` counters, `client_request_id`, the conversation-deletion receipt table, and every index above. Realtime reconciliation (§11) and history-sync resurrection protection (§12.10, §14.2) depend on them.

### 7.3 Pool, transactions and error mapping (`internal/db`)

- `db.Open(ctx, url)` creates a `pgxpool.Pool` (`MaxConns` 20, `MinConns` 2, `MaxConnIdleTime` 5m, `HealthCheckPeriod` 30s), pings it, and returns it plus `stdlib.OpenDBFromPool(pool)` for whatsmeow and goose. Both share the same pool.
- `db.InTx(ctx, pool, func(q *dbq.Queries, tx pgx.Tx) error) error` runs a `READ COMMITTED` transaction, commits on nil, rolls back on error or panic, and re-panics. When the commit itself fails, the error contains `db.ErrCommit`, and the changes can be stored even so. After any other error nothing is stored. Pass a context with a deadline: TS used 90 s timeouts for the media and deletion transactions; use `context.WithTimeout(ctx, 90*time.Second)` for those and 30 s elsewhere.
- `db.MapError(err) error` translates `*pgconn.PgError`:
  - `23505` (unique violation) → `apperr.Conflict("A resource with the same unique fields already exists")` unless the caller handles it first (quick messages, labels and contacts map specific constraints to their own codes and messages; see §14).
  - `23514` with constraint `users_last_admin` → 409 `LAST_ADMIN` "The last administrator cannot be removed.".
  - `pgx.ErrNoRows` → `apperr.NotFound("Resource not found")` only where TS relied on Prisma P2025 (`update`/`delete` of a missing row). Prefer explicit existence checks with the TS message instead.

### 7.4 Advisory locks (exact keys)

All locks except `zappaz:whatsapp` are **transaction-scoped** (`pg_advisory_xact_lock` / `pg_advisory_xact_lock_shared`). All are keyed with `hashtextextended(<key>, 0)`. Implement them as `db.LockXact(ctx, tx, key string)` and `db.LockXactShared(ctx, tx, key)`; never compute hashes in Go.

| Key | Mode | Taken by | Purpose |
|---|---|---|---|
| `<sessionId>` (the bare id) | exclusive | every chat-store write (§14.2), conversation delete, session data cleanup | Serializes ingestion per session |
| `media-session:<sessionId>` | shared for media writers; exclusive for whole-session cleanup | §16.4, `cleanupSessionData` | Media writers vs. session wipe |
| `media:<sessionId>:<conversationId>` | exclusive | media writers and per-conversation cleanup | One media writer per conversation |
| `session-quota:<userId>` | exclusive | session create, also to wait for one whose commit failed (§14.10); user removal | Max `SESSION_QUOTA_PER_USER` sessions per user (§6.2, default 20); no new session once the user is blocked |
| `webhook-quota:<userId>` | exclusive | webhook create | Max 100 per user, 20 per session |
| `global-webhook-quota` | exclusive | global webhook create | Max 50 global webhooks (`Maximum 50 global webhooks`, 429) |
| `zappaz:admin-setup` | exclusive | admin bootstrap | Concurrent startups |
| `zappaz:last-admin` | exclusive | trigger, set-role, user removal | Last-admin guard |
| `zappaz:whatsapp` | exclusive, for as long as the server runs, on a connection of its own | `db.InstanceLock`, before `engine.Start` | One server at a time runs the WhatsApp sessions (§12.16) |

**Lock ordering rule** (prevents deadlocks): `media-session:*` → `media:*` → `<sessionId>`. User removal takes `zappaz:last-admin` → `session-quota:<userId>`. Never take a media lock while holding the session ingestion lock. Never do storage or network I/O while holding the `<sessionId>` lock.

### 7.5 Migrations at startup

`zappaz serve` runs, in order: goose `Up` on the embedded `migrations` FS (Provider API: `goose.NewProvider(goose.DialectPostgres, sqlDB, fsys)` then `p.Up(ctx)`), then `sqlstore.NewWithDB(sqlDB, "postgres", waLog).Upgrade(ctx)`. `zappaz migrate` does the same and exits. Both are idempotent and safe to run concurrently (goose takes its own lock; whatsmeow upgrades inside a transaction).

### 7.6 sqlc

`sqlc.yaml`:

```yaml
version: "2"
sql:
  - engine: postgresql
    schema: internal/db/migrations
    queries: internal/db/queries
    gen:
      go:
        package: dbq
        out: internal/db/dbq
        sql_package: pgx/v5
        emit_json_tags: false
        emit_pointers_for_null_types: true
        emit_empty_slices: true
        overrides:
          - db_type: timestamptz
            go_type: time.Time
          - db_type: timestamptz
            nullable: true
            go_type:
              import: time
              type: Time
              pointer: true
          - db_type: jsonb
            go_type: encoding/json.RawMessage
```

Generated code is committed. `make generate` runs `sqlc generate`; CI fails if the tree is dirty afterwards. DB row types never leave the package that owns them: map them to domain structs and DTOs.

---

## 8. HTTP layer

Reference: `server/src/app.ts`, `create-app.ts`, `middleware/*.ts`, `common/http/*.ts`, `common/errors/*.ts`, `modules/frontend/route.ts`, `lib/client-ip.ts`, `lib/resource-limit.ts`. Captured real responses: [`docs/reference/http-captures.md`](reference/http-captures.md).

### 8.1 Server

- `net/http.Server` with `ReadHeaderTimeout` 10 s, `IdleTimeout` 90 s (TS `idleTimeout: 90`), no `ReadTimeout`/`WriteTimeout` (media streams and WebSockets are long-lived; per-request deadlines are applied by middleware and handlers instead), `MaxHeaderBytes` 64 KiB.
- `ErrorLog` routed to slog at warn level.
- One `chi.Router`. **Route parameters reach the handlers decoded**, as in Hono: chi matches the escaped path when a client escapes more than Go would (`%40` for `@`), so `decodeParams` decodes them after the match. **Strict trailing slashes are off in TS** (`strict: false`): `/api/v1/session/` must behave like `/api/v1/session`. Use `middleware.StripSlashes` from chi **only for paths that are not `/`**, placed before routing.
- `/api/ws` is a normal chi route whose handler upgrades (§11). It still passes through the global middleware stack, except that `privateResponse`, body limits and access logging must not break the upgrade (see §8.2 notes).

### 8.2 Global middleware order

Apply in exactly this order (outermost first). Each item names the TS source.

1. `recoverer`: catch panics, log `HTTP request panicked` with stack at error level, respond with the 500 JSON error (§8.4). Not in TS, required in Go.
2. `clientIP` (`lib/client-ip.ts`): resolve the client IP once and store it in the request context (§8.6).
3. `securityHeaders` (`middleware/security-headers.ts`): §8.7.
4. `privateResponse` (`middleware/private-response.ts`): if the path matches `^/(api|admin|mcp)(/|$)` or equals `/docs` or `/openapi.json`, **or** the request has any of the headers `Cookie`, `Authorization`, `X-Api-Key`: set `Cache-Control: private, no-store` and `Pragma: no-cache`, and force `Cache-Control: private, no-store` again just before the header is written (wrap the `ResponseWriter`; handlers such as media serving must not be able to override it).
5. `requestLimits` (`middleware/request-limits.ts`): §8.5.
6. `accessLog` (`middleware/access-log.ts`): after the handler, log `HTTP request completed` with `{source:"http", function:"accessLog", method, path, status, durationMs}` at error (≥500), warn (≥400) or info level. Skip `/health` and paths starting with `/assets/`.
7. `cors` (`middleware/cors.ts`): §8.8.
8. Route-level middleware (rate limiter, auth guards; §8.9 and §9.6).

`notFound` and `methodNotAllowed` handlers both return the 404 JSON `ROUTE_NOT_FOUND` "Route not found" (Hono returns 404 for unknown method+path combinations too). The SPA fallback (§8.10) runs before this for `GET` requests.

### 8.3 Errors (`internal/apperr`)

```go
type Error struct {
    Status  int
    Code    Code      // string type; constants listed in Appendix B
    Message string
    Issues  []Issue   // only for VALIDATION_ERROR from schema validation
    Cause   error     // logged, never serialized
    Headers http.Header // e.g. Content-Range for 416, Retry-After for 429
}
func (e *Error) Error() string
func (e *Error) Unwrap() error
```

Constructors mirror the TS classes and their default statuses: `BadRequest` (400 `BAD_REQUEST`), `Validation` (400 `VALIDATION_ERROR`), `Unauthorized` (401), `Forbidden` (403), `NotFound` (404), `Conflict` (409), `RangeNotSatisfiable(size)` (416 `RANGE_NOT_SATISFIABLE`, adds `Content-Range: bytes */<size>`), `RateLimited` (429), plus `apperr.New(status, code, message)` for the rest. Read each TS class in `common/errors/` for its default message.

### 8.4 Error responses

`httpapi.WriteError(w, r, err)` is the single place that turns errors into responses. Rules, in order:

| Error | Status | Body |
|---|---|---|
| `*apperr.Error` with `Issues` | 400 | `{"ok":false,"error":{"code":"VALIDATION_ERROR","message":"Invalid request data","issues":[{"path":"a.b","message":"…","code":"…"}]}}` |
| other `*apperr.Error` | its status | `{"ok":false,"error":{"code":…,"message":…}}` plus its headers |
| malformed JSON body | 400 | `VALIDATION_ERROR` "Invalid JSON in request body" |
| unique violation not handled by the domain | 409 | `CONFLICT` "A resource with the same unique fields already exists" |
| `pgx.ErrNoRows` not handled by the domain | 404 | `NOT_FOUND` "Resource not found" (TS mapped Prisma `P2025` the same way) |
| anything else | 500 | `INTERNAL_SERVER_ERROR` "Internal server error" |

Messages are English and written for developers. The web UI never shows them: it translates the `code` (§29.7 entry 59), so each failure that a person can act on has its own code (Appendix B). `TestServerTextIsEnglish` and `TestErrorCodesAreDeclared` in `internal/archtest`, and `web/test/i18n/error-text.test.ts`, keep it that way.

Log every error once here: error level for ≥500, warn otherwise, with `{msg:"HTTP request failed", err, extra:{method, path, status}}`. On 416 also set `Cache-Control: private, no-store`.

**Validation issues must look like zod's.** The frontend and API users read `issues[].path` (dot-joined, array indices as numbers, `""` for the root), `message` and `code`. Use these zod v4 codes and messages for the common cases; anything rarer may use `custom` with a clear English message:

| Situation | `code` | `message` |
|---|---|---|
| wrong JSON type | `invalid_type` | `Invalid input: expected <string\|number\|boolean\|object\|array>, received <string\|number\|boolean\|object\|array\|null\|undefined>` |
| missing required field | `invalid_type` | `Invalid input: expected <type>, received undefined` |
| string too short / too long | `too_small` / `too_big` | `Too small: expected string to have >=N characters` / `Too big: expected string to have <=N characters` |
| number out of range | `too_small` / `too_big` | `Too small: expected number to be >=N` / `Too big: expected number to be <=N` |
| array too small / big | `too_small` / `too_big` | `Too small: expected array to have >=N items` / `Too big: expected array to have <=N items` |
| enum mismatch | `invalid_value` | `Invalid option: expected one of "a"\|"b"` |
| regex mismatch | `invalid_format` | `Invalid string: must match pattern /…/` (or the custom message TS defines, e.g. `Use a single line for the signature`) |
| unknown key in a strict object | `unrecognized_keys` | `Unrecognized key: "x"` (several: `Unrecognized keys: "x", "y"`) |
| refine/superRefine failures | `custom` | the TS message |

`internal/validate` provides a tiny builder: decode the body into `map[string]any` **or** a typed struct with `json.Decoder.UseNumber()`, then validate with explicit helper calls (`v.String("number").Required()`, `v.Int("delay").Min(0).Max(10000)`, `v.Strict(allowedKeys...)`) that append issues. Keep it under ~400 lines. Do not add a validation library.

Decoding rules that matter for parity:
- Non-strict zod objects **ignore unknown keys**; strict ones (`z.strictObject`, `.strict()`) reject them. Each TS schema tells you which.
- Zod defaults (`.default(x)`) apply when the key is missing or `undefined`, **not** when it is `null` (null fails unless `.nullable()`).
- Query strings are always strings in zod. `PageSchema` and `PageSizeSchema` keep the string value and echo it back unchanged in responses (`"page":"1"`).

### 8.5 Request body limits (`requestLimits`)

Port exactly:

- Limit = 16 KiB for paths starting with `/api/auth/` or `/api/ai/`, otherwise `MediaRequestBodyBytes`. The edit-message route adds its own 512 KiB limit (§19); multipart chat uploads use `MediaMultipartBodyBytes` (§15.8).
- If `Content-Length` is present and larger than the limit: 413 `PAYLOAD_TOO_LARGE` "Request body exceeds the configured request limit" **before** reading anything.
- Otherwise wrap `r.Body` in a limited reader that:
  - acquires the **body-reader semaphore (capacity 4)** lazily on the first `Read`. If it is full, the read fails with 429 `RATE_LIMITED` "Resource capacity exceeded; retry later";
  - starts a 15 s deadline on the first `Read`. If the deadline passes, the read fails with 408 `REQUEST_TIMEOUT` "Request body read timed out". The deadline also sets the read deadline of the connection to the past, because `Close` waits for a `Read` that waits for the client. `Close` of a body that was not read to its end sets a read deadline of 15 s, because `net/http` reads the rest before it answers;
  - fails with the 413 error when more than the limit has been read;
  - releases the semaphore on EOF, error or `Close`.
- Handlers propagate these read errors unchanged (they are `*apperr.Error`), so `WriteError` produces the right status. A JSON decode failure caused by a limit error must surface the limit error, not "Invalid JSON".
- Bodies are read lazily: authentication and route guards run before the first read, so unauthenticated uploads never consume the semaphore.

### 8.6 Client IP

`clientIP(r)`: if `TRUST_PROXY` is true and `X-Real-IP` parses with `net.ParseIP`, use it; otherwise use the host part of `r.RemoteAddr`. Never read `X-Forwarded-For`.

### 8.7 Security headers

Set on every response (values captured from the running TS server; keep the directive order):

```
Content-Security-Policy: default-src 'self'; base-uri 'self'; object-src 'none'; frame-ancestors 'none'; form-action 'self'; script-src 'self' 'wasm-unsafe-eval'; script-src-attr 'none'; style-src 'self' 'unsafe-inline'; img-src 'self' https: data: blob:; media-src 'self' blob: data:; font-src 'self' data:; worker-src 'self' blob:; frame-src https://www.youtube.com https://www.youtube-nocookie.com; connect-src 'self' <ws-origin>
Cross-Origin-Resource-Policy: same-origin
Cross-Origin-Opener-Policy: same-origin
Origin-Agent-Cluster: ?1
Referrer-Policy: strict-origin-when-cross-origin
X-Content-Type-Options: nosniff
X-DNS-Prefetch-Control: off
X-Download-Options: noopen
X-Frame-Options: DENY
X-Permitted-Cross-Domain-Policies: none
X-XSS-Protection: 0
Permissions-Policy: camera=(), microphone=(self), geolocation=(), payment=(), usb=()
```

- `<ws-origin>`: in production, `APP_URL` with `https→wss` / `http→ws`. In development, the request's own origin (scheme from TLS state, host from `r.Host`) converted the same way.
- No `Strict-Transport-Security` (TLS terminates at a proxy).
- **`/oauth/authorize` only:** `Cross-Origin-Opener-Policy: unsafe-none`. A website that opened the page as a popup would otherwise see it as closed while the person is still signing in (§9.8).
- **`/docs` only:** `script-src` becomes `'self' 'wasm-unsafe-eval' 'nonce-<nonce>' https://cdn.jsdelivr.net`. The nonce is 16 random bytes, standard base64 (with padding), new per request, stored in the request context for the docs template (§21).

### 8.8 CORS

Port Hono's `cors()` behaviour with these options; implement it in ~80 lines, no library:

- Every response gets `Access-Control-Allow-Credentials: true`, `Access-Control-Expose-Headers: Content-Length,HX-Redirect,Mcp-Session-Id,MCP-Protocol-Version,Content-Range,Content-Disposition,Accept-Ranges,Retry-After` and `Vary: Origin`, with or without an `Origin` header (captured from TS).
- `Access-Control-Allow-Origin: <origin>` is added only when the request's `Origin` is in `AllowedOrigins` (§6.3).
- Preflight (`OPTIONS` with `Access-Control-Request-Method`): respond 204 with `Access-Control-Allow-Methods: GET,POST,PUT,PATCH,DELETE,OPTIONS`, `Access-Control-Allow-Headers: Content-Type,Authorization,X-Api-Key,HX-Request,MCP-Protocol-Version,Mcp-Session-Id,Last-Event-ID,Range,X-Realtime-Socket-Id`, `Access-Control-Max-Age: 600`, plus the origin headers above, and stop the chain.

### 8.9 Rate limiter (`middleware/rate-limiter.ts`)

- **One shared limiter instance** for every route that lists `rateLimiter` in TS (§19 marks them). Key: client IP (or `unknown`). Fixed window of 5 s per key starting at the key's first hit; limit 100.
- On every limited route, set `RateLimit-Policy: 100;w=5`, `RateLimit-Limit: 100`, `RateLimit-Remaining: <max(0, 100-count)>`, `RateLimit-Reset: <seconds until window end, ceil>`.
- When `count > 100`: also `Retry-After: <same seconds>` and error 429 `RATE_LIMITED` with message `Rate limit exceeded. Blocked until <T>, five seconds.` where `<T>` = `time.Now().Add(5*time.Second).Format("15:04:05 GMT-0700 (MST)")` (JS `toTimeString()` style; exact zone text is not contractual).
- Memory: a `map[string]*window` under a mutex, swept every 30 s to drop expired windows. Cap the map at 100,000 keys; when full, evict expired entries first, then refuse new keys with 429 (fail closed).

### 8.10 Static SPA (`modules/frontend/route.ts`)

`internal/web` embeds `all:dist` (Vite output, §24). The SPA handler only handles `GET` and `HEAD`:

1. URL-decode the path. If decoding fails, fall through to 404.
2. Fall through (to the JSON 404) if the decoded path matches `^/(api|admin|health|mcp)(/|$)` or any segment starts with `.`.
3. If the path is `/`, ends with `/index.html`, or is `/sw.js` or `/manifest.webmanifest`: `Cache-Control: no-cache`.
4. If the file exists in the embedded FS, serve it with `http.ServeContent` (correct `Content-Type`, `ETag` from a build-time hash, `Last-Modified` = build time, `Range` support). Files under `/assets/` (content-hashed by Vite) get `Cache-Control: public, max-age=31536000, immutable` (improvement, §29).
   The build is embedded precompressed (§1.3 binary size): `internal/web/precompress` replaces each file that gzip shrinks by at least 5% with `name.gz` (level 9, no name or mtime in the header). On the first request the handler indexes the FS once: stored path, gzip flag, `Content-Type` (extension, else sniffed from the decoded bytes) and an ETag hashed from the stored bytes. A gzipped file is sent as stored, with `Content-Encoding: gzip` and ETag `"<hash>-gz"`, when `Accept-Encoding` allows gzip (q > 0, or `*`); otherwise it is decoded in memory and sent with ETag `"<hash>"`, so `Range` and conditional requests still go through `ServeContent`. Both carry `Vary: Accept-Encoding`. A `Range` on the gzip variant applies to the encoded bytes.
5. If not found: fall through to the JSON 404 when the path is `/assets` or under `/assets/`, has a file extension, or the `Accept` header does not contain `text/html`. Otherwise serve `index.html` with `Cache-Control: no-cache`.

`privateResponse` still applies: a request carrying a cookie gets `private, no-store` even for static files, exactly as in TS.

### 8.11 Health

`GET /health` → 200 `{"ok":true}`. No auth, no rate limit, not logged. It does **not** check the database (TS does not either); Docker uses it as a liveness check through `zappaz healthcheck` (§25.3).

### 8.12 Graceful shutdown

On `SIGINT`/`SIGTERM`: stop accepting connections (`srv.Shutdown` with a 20 s deadline), close realtime sockets with code 1001, stop jobs, disconnect every whatsmeow client (`cli.Disconnect()`, **not** `Logout`), release the lock of §12.16, stop the webhook dispatcher after draining (max 10 s), let the media files that are being stored end (5 s, and up to 5 s more after canceling them, §16.5), close the DB pool. The dispatcher comes after WhatsApp, so that an event that arrives until then is still delivered, and a webhook that does not answer cannot delay the server that waits for the sessions. A server that still waits for that lock stops waiting. A disable that waits for WhatsApp to unlink the device cannot use up the 20 s (§14.10). One that waits for a dial or another logout can, and so can a logout, archive or delete that gets no answer; the later steps are then skipped. A send, an edit or a deletion that WhatsApp does not answer cannot: from the signal it has 5 s left, plus the typing delay of a send (at most 10 s). A request to an AI provider ends at the signal (§9.9). Sessions that are still waiting for their first connection stop waiting at the signal (§12.16). Exit 0. A second signal exits immediately with code 1.

---

## 9. Authentication and authorization

Reference: `server/src/lib/auth.ts`, `lib/auth-policy.ts`, `lib/api-key-scope.ts`, `middleware/auth.ts`, `middleware/role.ts`, `middleware/session.ts`, `modules/auth/route.ts`, `db/initialize-admin.ts`, `db/create-admin.ts`, `db/utils.ts`. Every response body below was **captured from the running TS server** (Better Auth 1.7.15).

zappaz-go replaces Better Auth with `internal/auth` (~1,200 lines plus tests). The HTTP surface under `/api/auth/*` keeps Better Auth's paths, request bodies, response shapes and error messages, so the frontend only swaps its client library (§24.4).

### 9.1 Passwords

- argon2id via `golang.org/x/crypto/argon2.IDKey(pw, salt, 2, 19*1024, 1, 32)` with a 16-byte random salt, stored as a PHC string: `$argon2id$v=19$m=19456,t=2,p=1$<b64 salt>$<b64 hash>` (raw std base64, no padding). Verify with `subtle.ConstantTimeCompare`. Parse the parameters from the stored string, so they can change later.
- Hashing costs ~19 MiB and tens of milliseconds: guard `Hash` and `Verify` with a semaphore of 2. Wait for a slot while the request context lives, up to 10 s; then fail with 429 `RATE_LIMITED` "Resource capacity exceeded; retry later".
- Unknown email on sign-in still runs `Verify` against a fixed dummy hash, so response time does not reveal whether an account exists.
- Password length 8–128 characters everywhere (`len([]rune(pw))`, like JS string length on BMP text).

### 9.2 Browser sessions and the cookie

- Token: 32 random bytes, base64url without padding. Store `sha256(token)` in `auth_sessions.token_hash`, never the token.
- Cookie name: `zappaz.session_token` in development and `__Secure-zappaz.session_token` in production. Value: `<token>.<sig>` where `sig = base64std(HMAC-SHA256(CLIENT_SECRET, token))`, URL-escaped (same construction as Better Auth). Check the signature before touching the DB, and ignore cookies with a bad signature.
- Attributes: `Max-Age=86400; Path=/; HttpOnly; SameSite=Lax`, plus `Secure` in production. Clearing sends the same name with `Max-Age=0`.
- Lifetime: **fixed 24 h** from creation, no sliding renewal (Better Auth's default `updateAge` equals `expiresIn` here, so it never renewed in TS). Record `ip_address` = client IP (§8.6) and `user_agent`.
- Never return a session token in a JSON body (§29).

### 9.3 API keys

- Plaintext: `zappaz_` + 64 random characters from `[A-Za-z]` (crypto/rand with rejection sampling). `start` = first 12 characters (e.g. `zappaz_AbCdE`). Store `key_hash = base64url(sha256(plaintext))` without padding.
- **Verification** (`auth.VerifyAPIKey`), in this order, mapping every failure except rate limiting to 401 "Invalid or expired API key":
  1. Look up by `key_hash`. Missing → 401.
  2. `enabled = false` → 401. `expires_at <= now` → 401. Keep expired keys in the table: the UI shows them as "Expirada".
  3. **Rate limit** (Better Auth algorithm, one atomic SQL statement): if `last_request IS NULL` or `now - last_request > rate_limit_window_ms`, set `request_count = 1, last_request = now`. Else if `request_count >= rate_limit_max` → 429 `RATE_LIMITED` "API key rate limit exceeded" and **do not** update `last_request`. Else `request_count += 1, last_request = now`.

     ```sql
     -- name: TouchAPIKey :one
     UPDATE api_keys SET
       request_count = CASE WHEN last_request IS NULL OR @now::timestamptz - last_request > make_interval(secs => rate_limit_window_ms / 1000.0)
                            THEN 1 ELSE request_count + 1 END,
       last_request = @now::timestamptz,
       updated_at = @now::timestamptz
     WHERE id = @id AND (last_request IS NULL
                         OR @now::timestamptz - last_request > make_interval(secs => rate_limit_window_ms / 1000.0)
                         OR request_count < rate_limit_max)
     RETURNING id;
     -- no row → rate limited
     ```
  4. Load the owner. Missing or `banned` → 401 "Access denied".
- **Rechecks of an open WebSocket skip step 3** (`auth.RecheckUser`, §11.4): they do not count, do not write `last_request`, and a key over its limit still passes. Every other step applies (§29.7 entry 67). Every `RequestUser` call counts one: one per HTTP request, MCP request and WebSocket handshake, and two on the routes guarded by both `Authenticate` and `RequireSessionAuth` (`PUT /api/v1/session/{sessionId}`, `DELETE /api/v1/session/{sessionId}/remove` and `GET /api/v1/session/{sessionId}/send-message-history`).
- Scope: `{"scope":"global"}` ↔ `permissions {"global":["sessions"]}`; `{"scope":"session","sessionId":"…"}` ↔ `permissions {"sessions":["…"]}`. The DB stores `scope` + `scope_session_id`; the JSON fields are derived.

### 9.4 The `/api/auth/*` router

Mount one handler at `/api/auth/*`. Body limit 16 KiB (§8.5). Run these checks **before** anything else, in order (TS `appEndpoints.onRequest`):

1. `METHOD path` (path without the `/api/auth` prefix) must be in the allow-list below. Otherwise **404** `{"message":"Not found","code":"ROUTE_NOT_FOUND"}`.
2. If the request has an `X-Api-Key` header: **403** `{"message":"Login session required","code":"FORBIDDEN"}`.
3. For `POST`: if `Origin` is present and not in `AllowedOrigins`, or `Origin` is absent and a `Cookie` header is present: **403** `{"message":"Untrusted request origin","code":"UNTRUSTED_ORIGIN"}`.
4. **Production only** (Better Auth enables its limiter only in production; development has none): rate limit per `(client IP, path)` with fixed windows: `/sign-in/email` 5 per 600 s; `/change-password` and `/change-email` 3 per 10 s; every other auth path 100 per 10 s. On excess: **429** `{"message":"Too many requests. Please try again later.","code":"RATE_LIMITED"}` with header `X-Retry-After: <seconds until the window ends>`. In-memory, same structure as §8.9.

Error bodies on this router are Better Auth style, **not** the app's `{ok:false}` envelope: `{"message":"…","code":"…"}`. Every error of the table has both fields, with a code from Appendix B. Failures that are not specific to this router keep the envelope of §8.4: 408, 413, 429 for capacity, and 500. TS left the code out of some errors and answered others, such as `APIError('FORBIDDEN')`, with an empty body; Go does not (§29.7 entry 59).

**User JSON** (`authUserJSON`), used by every endpoint that returns a user. Constant fields stay for compatibility with the documented schema:

```json
{"name":"Admin","email":"admin@example.com","emailVerified":false,"image":null,
 "createdAt":"2026-12-01T23:55:15.949Z","updatedAt":"2026-12-01T23:55:15.949Z",
 "role":"ADMIN","banned":false,"banReason":null,"banExpires":null,
 "lastName":"Zappaz","phone":null,"id":"…"}
```

`name` is `users.first_name`. Emails are lower-cased on every write and lookup.

**Allow-list and behaviour:**

| Endpoint | Auth | Body / query | Success | Errors (status, body) |
|---|---|---|---|---|
| `GET /get-session` | cookie optional | — | `{"session":{"expiresAt","createdAt","updatedAt","ipAddress","userAgent","userId","impersonatedBy":null,"id"},"user":User}`, or the JSON literal `null` (200) when there is no valid session or the user is banned | — |
| `POST /sign-in/email` | none | `{email, password, rememberMe?, callbackURL?}` (unknown keys ignored) | `{"redirect":false,"user":User}` + Set-Cookie | 400 `{"message":"Invalid email","code":"INVALID_EMAIL"}`; 401 `{"message":"Invalid email or password","code":"INVALID_EMAIL_OR_PASSWORD"}`; 403 `{"message":"You have been banned from this application. Please contact support if you believe this is an error.","code":"BANNED_USER"}` |
| `POST /sign-out` | cookie optional | — | `{"success":true}`; deletes the session if the cookie is valid and always clears the cookie | — |
| `POST /update-user` | cookie | strict `{name?, lastName?, phone?}`: name/lastName trimmed 1–100, phone `^\d{7,15}$`, at least one key | `{"status":true}` | 400 `{"message":"Invalid profile input","code":"VALIDATION_ERROR"}`; 401 |
| `POST /change-email` | cookie | `{newEmail, callbackURL?}` | `{"status":true}`. If another user already has the email, **still** answer `{"status":true}` and change nothing (anti-enumeration, captured) | 400 `{"message":"[body.newEmail] Invalid email address","code":"VALIDATION_ERROR"}`; 400 `{"message":"Email is the same","code":"BAD_REQUEST"}` |
| `POST /change-password` | cookie | strict `{currentPassword (min 1), newPassword (8–128), revokeOtherSessions?}` | Update the hash; delete **all** of the user's auth sessions; create a new session and set its cookie; delete **all** the user's API keys and OAuth connections. Response `{"user":User}` | 400 `{"message":"Invalid password input","code":"VALIDATION_ERROR"}`; 400 `{"message":"Invalid password","code":"INVALID_PASSWORD"}` |
| `POST /api-key/create` | cookie, actor not banned | strict `{name (trim 1–100), metadata: scope, expiresIn?: int 3600–31536000 or null}` | Full key object including `key` (below) | 401 (no session); 403 (banned actor, or a session scope the actor neither owns nor administers, or unknown session); 400 `{"message":"Invalid API key input","code":"VALIDATION_ERROR"}` |
| `GET /api-key/list` | cookie | `sortBy=createdAt`, `sortDirection=asc\|desc` (default desc; ignore other values) | `{"apiKeys":[key without "key"],"total":N}` (only the caller's keys) | 401 |
| `POST /api-key/delete` | cookie | strict `{keyId}` | `{"success":true}` | 404 `{"message":"API Key not found","code":"KEY_NOT_FOUND"}` (also for other users' keys) |
| `GET /oauth/request` | cookie optional | the query with which an app opened `/oauth/authorize` | `{"app":{"name","host","company"},"user":User or null,"sessions":[{"id","displayName","jid"}]}`, with the caller's own sessions that are not archived; or `{"redirectTo"}` with an error for the app (§9.8) | 400 `{"message":"This app cannot connect with a sign-in. Use an API key","code":"OAUTH_APP_UNKNOWN"}` |
| `POST /oauth/authorize` | cookie | strict `{query, sessionId?, allow}`; `query` is the raw query of the page | `{"redirectTo"}`, with `code` or `error` (§9.8) | 400 as above; 400 `{"message":"Invalid authorization input","code":"VALIDATION_ERROR"}`; 401; 403 when the session is not one of the listed ones, also for an administrator |
| `GET /oauth/list` | cookie | — | `{"connections":[{"id","app","sessionId","displayName","jid","createdAt","lastUsedAt"}]}`, newest first, only the caller's | 401 |
| `POST /oauth/delete` | cookie | strict `{connectionId}` | `{"success":true}` | 400 `{"message":"Invalid app connection input","code":"VALIDATION_ERROR"}`; 401; 404 `{"message":"App connection not found","code":"OAUTH_CONNECTION_NOT_FOUND"}` (also for another user's) |
| `GET /admin/list-users` | admin | `limit`, `offset` (non-negative ints; ignore invalid values), `filterField=role` + `filterValue` + `filterOperator=eq` (ignore other filters) | `{"users":[User],"total":N}` plus `"limit":n` when a valid limit was given and `"offset":n` when a valid offset > 0 was given. Order: `created_at, id` | 401; 403 |
| `POST /admin/create-user` | admin | strict `{email, password, name, role?, data:{lastName, phone?: string\|null}}` | `{"user":User}` | 400 `{"message":"Invalid user input","code":"VALIDATION_ERROR"}`; 400 `{"message":"User already exists. Use another email.","code":"USER_ALREADY_EXISTS_USE_ANOTHER_EMAIL"}` |
| `POST /admin/update-user` | admin | strict `{userId, data:{name?, lastName?, email?, phone?: string\|null}}`, `data` non-empty | the **bare** User object (not wrapped) | 400 `{"message":"Invalid user input","code":"VALIDATION_ERROR"}`; 404 `{"message":"User not found","code":"USER_NOT_FOUND"}`; 400 duplicate email as above |
| `POST /admin/set-role` | admin | strict `{userId, role}` | `{"user":User}` | 400 `{"message":"Invalid user input","code":"VALIDATION_ERROR"}`; 404 `{"message":"User not found","code":"USER_NOT_FOUND"}`; 409 `{"message":"The last administrator cannot be removed.","code":"LAST_ADMIN"}` |
| `POST /admin/set-user-password` | admin | strict `{userId, newPassword}` | `{"status":true}`; then delete all of that user's auth sessions, API keys and OAuth connections | 400 `{"message":"Invalid password input","code":"VALIDATION_ERROR"}`; 404 `{"message":"User not found","code":"USER_NOT_FOUND"}` |
| `POST /admin/remove-user` | admin | strict `{userId}` | `{"success":true}` | 400 `{"message":"Invalid user input","code":"VALIDATION_ERROR"}`; 404 `{"message":"User not found","code":"USER_NOT_FOUND"}`; 409 last admin (checked **before** the self check); 400 `{"message":"You cannot delete your own account.","code":"SELF_DELETE"}` |

"admin" means: valid cookie session (else 401), and the actor exists, is not banned and has role `ADMIN` (else 403). Where the table gives only a status, the body is 401 `{"message":"Unauthorized","code":"UNAUTHORIZED"}` and 403 `{"message":"Forbidden","code":"FORBIDDEN"}`.

**API key object** (captured; `key` only on create):

```json
{"configId":"default","name":"global key","start":"zappaz_AbCdE","referenceId":"<userId>","prefix":"zappaz_",
 "key":"zappaz_…64 letters…","refillInterval":null,"refillAmount":null,"lastRefillAt":null,"enabled":true,
 "rateLimitEnabled":true,"rateLimitTimeWindow":60000,"rateLimitMax":120,"requestCount":0,"remaining":null,
 "lastRequest":null,"expiresAt":null,"createdAt":"…","updatedAt":"…",
 "permissions":{"global":["sessions"]},"metadata":{"scope":"global"},"id":"…"}
```

**Remove-user sequence** (TS `authPolicy`): validate → load target (404) → if the target is a non-banned admin and there is at most one non-banned admin → 409 → if target is the actor → 400 → `UPDATE users SET banned = true` (blocks new access first; the trigger allows banning a non-last admin) → delete the target's auth sessions → for each of the target's WhatsApp sessions call `sessions.Remove` (full cleanup, §14.10) → delete the user (cascades API keys). If a step fails, return the error; a retry finishes the job because each step is idempotent. The checks, the block, the end of the logins and the list of sessions are one transaction, committed before the first `sessions.Remove`, so a later failure leaves the account blocked. That transaction also takes `session-quota:<userId>`, so no session can be created after the list is read (§14.10).

**Last-admin protection** has two layers, like TS: the explicit count check above gives the friendly 409, and the DB trigger (§7.2) closes the race. Map the trigger error (`23514`, constraint `users_last_admin`) to the same 409 message.

### 9.5 Resolving the caller (`auth.RequestUser`)

```go
type Principal struct {
    User  User          // id, email, first/last name, phone, role, banned, createdAt
    Scope *APIKeyScope  // nil for cookie sessions
}
func (a *Auth) RequestUser(ctx context.Context, r *http.Request) (*Principal, error) // (nil, nil) = anonymous
```

- If the `X-Api-Key` header is **present** (even empty): empty or longer than 1024 characters → 401 "Invalid API key"; otherwise §9.3 verification; the result's `Scope` is the key's scope.
- Otherwise read the cookie session. Missing, invalid, expired, or user banned → `(nil, nil)`.
- Cache nothing across requests. Each request costs one or two indexed lookups; that is fine.
- `RecheckUser` has the same signature and result, without the rate limit (§9.3). Only the realtime socket uses it, after its handshake.

`canAccessSession(p, session) = !p.User.Banned && (p.User.Role == ADMIN || p.User.ID == session.UserID) && (p.Scope == nil || p.Scope.Kind == global || p.Scope.SessionID == session.ID)`.

### 9.6 Route guards (`internal/auth/guards.go`)

Each guard is a chi middleware that stores results in the request context. Port `middleware/auth.ts`, `role.ts` and `session.ts` exactly, including messages and statuses:

| Guard | Behaviour |
|---|---|
| `Authenticate` (TS `authMiddleware`) | `RequestUser`; nil → 401 "Access denied". If the scope is `session`: unless the request is `GET /api/v1/session` (listing), reject with 403 "API key is restricted to one session" when the path starts with `/admin/` or the route's `{sessionId}` differs from the scope's. Then `requireTrustedOrigin`. Then store the principal and the realtime origin (§10). |
| `requireTrustedOrigin` (helper) | Skip when the request has `X-Api-Key` or the method is GET, HEAD or OPTIONS. Otherwise `Origin` must be present and in `AllowedOrigins`, else 403 `UNTRUSTED_ORIGIN` "Untrusted request origin". |
| `RequireSession` | Load `wa_sessions` by `{sessionId}`; missing → **401** `SESSION_NOT_FOUND` "Unknown session". Runs before authentication on many routes (TS order; keep it). |
| `RequireSessionAuth` | Needs the loaded session (else 401 "Unknown session"). `RequestUser`; if the principal exists and `canAccessSession`: `requireTrustedOrigin`, store principal and realtime origin. Otherwise 401 "Access denied". |
| `RequireRole(roles…)` | No principal → 401 "Access denied"; role not in the list → 403 "Access denied". |
| `RequireLogin` | After `Authenticate`. An API key → 403 "This needs a login; an API key does not work here". Not in TS (§9.9). |
| `RequireEnabledSession` | `session.Enabled` false → 400 `SESSION_NOT_ENABLED` "Session not enabled". Uses the DB row loaded by `RequireSession`. |
| `RequireConnectedSession` | The engine reports the session is not connected → 400 `SESSION_NOT_CONNECTED` "Session not connected". |
| `RequireMcpAccess` | §20.2. |

Errors thrown by `RequestUser` inside `RequireSessionAuth` propagate (a bad API key is 401 "Invalid or expired API key", a rate-limited key 429), exactly as in TS. Realtime differs (§11.4): the checks of an open socket call `RecheckUser`, so a rate-limited key is still authorized there, and a bad key means "not authorized" instead of an error.

### 9.7 Administrator bootstrap and CLI

At startup, before the HTTP server starts (TS `initializeAdmin`), in one transaction holding `zappaz:admin-setup`:

1. If users exist and `ADMIN_RESET_PASSWORD` is false → done.
2. Validate `ADMIN_EMAIL`/`ADMIN_PASSWORD`; invalid or missing → **fatal**: `Set a valid ADMIN_EMAIL and ADMIN_PASSWORD (8–128 characters) for initial setup or password reset.`
3. No users → create `{email, first_name:"Admin", last_name:"Zappaz", role:"ADMIN"}` and log info `Initial administrator created`.
4. Reset → the user with that email must be an `ADMIN`, else fatal `ADMIN_EMAIL must identify an existing administrator to reset the password.`; set the password, delete its auth sessions, API keys and OAuth connections, log warn `Administrator password reset. Remove ADMIN_RESET_PASSWORD before the next restart.`

`zappaz create-admin` (TS `db:create-admin`): reads the same two variables, creates the admin, prints `Administrator created`, or exits 1 with `Administrator creation failed. Check ADMIN_EMAIL, ADMIN_PASSWORD, database connectivity and whether the email already exists.` Never print the values.

Expired `auth_sessions` rows are deleted by the hourly job (§22).

### 9.8 OAuth for ChatGPT and Claude (new, §29.7, entries 95 to 97)

ChatGPT cannot send an API key to `/mcp`, so Zappaz is also a small OAuth 2.1 server for the two websites. A **connection** belongs to one user and one WhatsApp session. No SDK package offers the server side, and no dependency was added.

- **Discovery** (`internal/httpapi/discovery.go`), public JSON: `/.well-known/oauth-protected-resource/mcp` and `/.well-known/oauth-protected-resource` (RFC 9728) and `/.well-known/oauth-authorization-server` (RFC 8414). The issuer is `APP_URL` and the resource is `APP_URL/mcp`, both character by character. `offline_access` is only in the second document.
- **Apps:** the table `oauthApps` in `internal/auth/oauth_authorize.go` has the client ID and the redirect URI of each app. Both are compared as whole strings, and the client metadata documents are never read, so the server makes no request for them.
- **Request** (`GET /oauth/authorize`, a page of the web app): an unknown client or redirect URI, or a repeated one, stays on the page. Every other error goes back to the app: `unsupported_response_type`, `invalid_request` (no `response_type`, or no PKCE with S256), `invalid_target` (another resource) and `access_denied`. Every answer has `iss` (RFC 9207), and `state` when the app sent it. The server checks the request again when the person answers.
- **The page** shows the app and its host, the account, the sessions, what the app can do, and who gets the data. With several sessions none is chosen beforehand. The sign-in form is on the same page, so no address to return to is read from the outside. The answer is JSON with the address, and the page opens it in its own place in the history: a form that is answered with a redirect would need the app's address in `form-action`. **Allow** works only after the window has had the focus for a second (`useSettledFocus`), against a website that closes a window over this one between the two clicks of a double click.
- **Code:** one minute, one use. It is stored in a transaction that holds the user row and the session row and checks the login again, so that a password change or a deletion of the session at the same moment leaves none. A deletion of the session removes its codes first, in the order in which an exchange takes the rows. A code used twice ends the connection it made.
- **`POST /api/oauth/token`**, guards `Rate`, body limit 16 KiB, form body, no CORS: `authorization_code` with `code`, `redirect_uri`, `client_id`, `code_verifier` and `resource`, and `refresh_token` with `client_id` and an optional `resource`. Errors are those of RFC 6749, section 5.2, with 400, and 500 `server_error` for a failure of the server. The two guards before the handler answer as everywhere else: 413 for the body limit and 429 for the rate limit, in the format of §8.4. A wrong request does not use up the code.
- **Tokens** are opaque, start with `zappaz_` so that the log sanitizer finds them (§23), and only their SHA-256 is stored. An access token lasts one hour. A refresh token lasts 30 days and is replaced on each use. A replaced one still works for a minute, for an answer that got lost or two refreshes at once; after that, its use ends the connection.
- **Every use is checked in the database:** the token, the resource, the user (not banned) and the session (`canAccessSession`, §9.5). An access token works only on `/mcp`.
- **A connection ends** when the person disconnects it, changes the password or gets a new one from an administrator, is removed or blocked, or when the session is deleted. A new `APP_URL` makes its tokens useless, and the list shows only the connections of the current one.
- **Tables** (`00008_oauth.sql`): `oauth_connections`, `oauth_codes` and `oauth_tokens`, which cascade from the user and the session.
- **Tests:** `TestOAuthFlow` signs in with the SDK's own client; `TestOAuthToken`, `TestOAuthRefreshGrace`, `TestOAuthTokenAtOnce`, `TestOAuth…During…` for two requests that meet, `TestOAuthRevocation`, `TestOAuthRequest`, `TestOAuthAuthorize`, `TestOAuthConnections`; `web/test/account/oauth-browser.test.ts`.

### 9.9 AI providers (`internal/ai`)

Not in TS ([#137](https://github.com/benalexb/zappaz-go/issues/137), §29.7). The accounts that users have at AI providers, for the translation of the chat and the text of voice messages. Contracts, limits and errors are in `docs/ai-providers.md`.

- **Table** `ai_connections` (`00009_ai_connections.sql`), which cascades from the user. A partial unique index allows one connection per user that translates, and another one (`00012_transcription.sql`) one that transcribes, which needs a `transcription_model`. Changes for one user run one after the other, with a lock on the user's row.
- **Keys**: AES-256-GCM with a random nonce. The key comes from `CLIENT_SECRET` through HKDF-SHA-256. The id, the user, the provider and the address are the additional data, so a stored key does not work in another row or for another address.
- **Requests** go through `internal/outbound` (§18) with 60 s in total, the `AI` semaphore (§16.8), and at most 1 MiB each way, or up to 6.4 MB to the provider for a recording (§9.10). One user can have 4 tests, sign-ins and drafts (§9.10) running, and all requests end at the signal to stop (§8.12). OpenRouter, OpenAI and compatible services share the Chat Completions API; Anthropic has the Messages API. An error of a provider never becomes a 401, which would end the login in the web app.
- **OpenRouter with one button** ([#140](https://github.com/benalexb/zappaz-go/issues/140), `signin.go`): PKCE with `S256`. The state and the verifier are in memory, one start per user, for an hour. The code is exchanged on the server and used up by the first return with the right state; the browser that leaves does not cancel it.
- **Tests:** `TestSignIn`, `TestSignInFailures`, `TestSignInBrowserLeaves`, `TestSignInRoutes`, `TestConnections`, `TestChangedSecret`, `TestKeyIsBoundToItsRow`, `TestConnectionLimit`, `TestCreatePrivateAddress`, `TestRequestPerProvider`, `TestProviderFailures`, `TestProviderTextStaysOut`, `TestClientOptions`, `TestClientRefusesPrivateAddress`, `TestSeal`, `TestStoredFormat`, `TestSlowProvider`, `TestServeShutdownDuringAIRequest`, `TestAIConnectionRoutes`; `web/test/account/ai-connections-browser.test.ts`.

### 9.10 Chat translation (`internal/ai`)

Not in TS ([#138](https://github.com/benalexb/zappaz-go/issues/138), §29.7). Received text messages in the language of the reader, and what the user writes in the language of the other person ([#139](https://github.com/benalexb/zappaz-go/issues/139)), through the connection of §9.9 that the user chose for it. Contracts, limits and rules are in `docs/chat/translation.md`.

- **Tables** (`00010_translations.sql`): `ai_conversation_settings` for each user and conversation, and `ai_translations` for each message, user and language. Both cascade. A trigger on `wa_messages` deletes the translations when `text` or `deleted_at` changes, whatever code changes it. The insert locks the message and compares its text, so an answer for an older text is not stored.
- **What the user writes** (`00011_outgoing_translation.sql`, `outgoing.go`): two more settings, and `ai_originals` with what a user typed for a message that was sent as a translation. The same trigger deletes it. The server translates a draft and stores nothing; the message goes out through the normal route, and then the browser stores the original. The request has only the draft, without other messages. It takes one of the 4 places of §9.9 and does not wait for the received messages.
- **Requests** carry the messages of one sender, up to 4,000 characters, newest first; a message without a known sender goes alone. One user has 3 at the provider at once, besides the tests of §9.9, and the rest wait. Two calls for the same message, user and language share one request. A request at the provider outlives the browser that asked for it. A failure ends the requests that wait, except `AI_REQUEST_REFUSED` and an answer that cannot be used, which can be about the text, and `AI_UNAVAILABLE` for the messages of only one sender.
- **Voice messages** ([#141](https://github.com/benalexb/zappaz-go/issues/141), `00012_transcription.sql`, `transcribe.go`): `ai_transcripts` for each message and user, which cascades and which the same trigger clears when the message is deleted. `media.Service.Speech` gets the file as for playing it (§16.5) and converts it (§16.6). The request is the form of `POST /audio/transcriptions` that OpenAI and OpenRouter share. One user has 2 running, and up to 20 with those that wait. The work goes on when the browser leaves, also before the request, because the user pressed the button for it. After the wait, the message, the ban and the access to the session are checked again. A failure that no browser hears about is logged. A text over 50,000 characters is not used. The translation takes the transcript as the text of the message. The MCP tool `transcribe_voice_message` (§20.3) makes and returns the same transcript, but takes one of the 2 places only when it is free at once, and otherwise answers `AI_BUSY`: requests that wait would go to the provider after the user has disconnected the app or deleted the key, and would come before the clicks of the user.
- **Answers** are checked: an entry with an unknown or repeated id, without text, with a link or mention that was lost or added, or with more than ten times the length plus 200 characters is not used.
- **Tests:** `internal/ai/translate_test.go`, `outgoing_test.go`, `transcribe_test.go`, `prompt_test.go` and `input_test.go`, `internal/media/speech_test.go`, `internal/db/transcription_test.go`, `TestTranslationRoutes`, `TestRealtimeEventForUser`; `web/test/chat/translation*.test.ts`, `web/test/chat/writing-browser.test.ts`, `web/test/chat/transcript-browser.test.ts` and `web/test/i18n/chat-browser.test.ts`.

---

## 10. Internal event bus

Reference: `lib/chat-events.ts`, `lib/app-events.ts`, `lib/pub-sub.ts`, `lib/webhook-log-events.ts`, `lib/webhook-log-publisher.ts`.

`internal/events` is a typed, in-process, synchronous fan-out bus. Three event types:

```go
type ChatChange struct {
    SessionID      string
    ConversationID string // optional
    ContactID      string // optional
    MessageID      string // optional: wa_messages.id (row id)
    MediaID        string // optional
    Source         Source // "live" | "history" | "send" | "update" ("" means "update")
    MessagesPruned bool   // retention/clear: publish the conversation even if it is empty now
    Typing             *Typing             // {ConversationID}
    DeletedConversation *DeletedConversation // {ConversationID, DeletedAt}
    State              *SessionState       // {Connected, Enabled, SyncStatus, SyncProgress}
    ForUser            *ForUser            // {UserID, Event, Data}: only for the tabs of one user (§9.10)
}

type AppInvalidation struct {
    Resource  Resource // sessions | webhooks | usage | logs | conversation-labels | quick-messages
    SessionID string
    WebhookID string   // "" → null in JSON
    OwnerID   string   // "" → no owner (only admins are notified)
    Deleted   bool
    Origin    *RealtimeOrigin // set by PublishApp from ctx; nil for background work
}

type WebhookLogCreated struct{ Log webhooks.LogDTO } // carries sessionId and webhookId
```

Rules:

- `Publish*` is called **after** the DB transaction commits, never inside it.
- Subscribers must not block: they copy what they need into their own bounded queue and return. The bus calls subscribers synchronously in registration order and recovers (and logs) a subscriber panic.
- `RealtimeOrigin{SocketID, UserID}` travels in the request context. `auth.Authenticate` and `auth.RequireSessionAuth` read the `X-Realtime-Socket-Id` header and store it with `events.WithOrigin(ctx, …)`. `PublishApp(ctx, inv)` copies it into `inv.Origin`. Code that runs outside a request (the WhatsApp engine, jobs) uses a background context, which carries no origin, matching the explicit `origin: null` in TS.
- Every place TS calls `publishChatChange`, `publishAppInvalidation` or `publishWebhookLogCreated` must have a Go equivalent. Grep TS for those three names and keep a checklist in the PR.

---

## 11. Realtime WebSocket

Reference: `server/src/realtime/*.ts`, frontend `src/atoms/realtime-app.ts`, `realtime-chat.ts`, `realtime-logs.ts`, `src/lib/realtime-schemas.ts`, `src/lib/chat/schemas.ts`.

Socket.IO is replaced by a **native WebSocket** at `GET /api/ws` with a tiny JSON protocol. A TypeScript class (`web/src/lib/realtime-socket.ts`, §24.3) implements the subset of the `socket.io-client` API the frontend uses, so the atoms change only their import line.

### 11.1 Wire protocol (version 1)

Every frame is one JSON text message with a short type field `t`. Binary frames are a protocol error (close 1003).

| Direction | Frame | Meaning |
|---|---|---|
| S→C | `{"t":"open","id":"<socketId>"}` | Handshake accepted. `socketId` is a random 20-character base64url string. Equivalent of Socket.IO `connect`. |
| S→C | `{"t":"connect_error","data":{"code":"UNAUTHORIZED","message":"Access denied"}}` then close `4401` | Handshake rejected (auth). |
| S→C | `{"t":"connect_error","data":{"code":"RATE_LIMITED","message":"Too many realtime requests","retryAfterMs":10000}}` then close `4429` | Handshake rejected (budget). |
| C→S | `{"t":"emit","event":"<name>","data":<any>,"ack":<int, optional>}` | Client event; `ack` present when the client expects an answer. |
| S→C | `{"t":"ack","ack":<int>,"data":<any>}` | Answer to a client event. |
| S→C | `{"t":"event","event":"<name>","data":<any>}` | Server event. |
| S→C | `{"t":"ping"}` every 15 s | Heartbeat. |
| C→S | `{"t":"pong"}` | Must arrive within 10 s of a ping, or the server closes with `4408`. |
| S→C | close `4000` "server disconnect" | Server-initiated disconnect: the periodic re-authentication found the credentials rejected (§11.4). The client must **not** auto-reconnect (Socket.IO reason `io server disconnect`). |
| S→C | close `1001` | Server shutting down; the client auto-reconnects. |

Limits: read limit 16,384 bytes per frame (`c.SetReadLimit(16384)`, TS `maxHttpBufferSize`), compression disabled, unknown `t` values or malformed JSON → close `1008`.

### 11.2 Upgrade (TS `allowRequest` + `io.use`)

Before `websocket.Accept`:

1. If `Origin` is present and not in `AllowedOrigins`: plain HTTP 403.
2. If any query parameter name matches `(?i)token|authorization|api.?key`: plain HTTP 403.
3. Resolve the client IP (§8.6).

Then accept (`websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: <hosts of AllowedOrigins>, CompressionMode: websocket.CompressionDisabled})`) and run the handshake **inside** the socket, so rejections reach browser code (a pre-upgrade 401 is invisible to the `WebSocket` API):

1. Handshake budget for identity `address:<ip>` (§11.5) → none → `connect_error` RATE_LIMITED.
2. `auth.RequestUser` with the upgrade request's `Cookie` and `X-Api-Key` headers. `nil` → UNAUTHORIZED. A rate-limited API key → RATE_LIMITED. Any other error, such as a database that fails or a server that stops, says nothing about the credentials → log `Socket authentication failed` and RATE_LIMITED, so that the client tries again and keeps its drafts (§29.7 entry 71).
3. User budget for identity `user:<id>`: an operation slot, then a connection slot (max 5 per user). Either missing → RATE_LIMITED.
4. Send `open` with the socket id and start the per-socket goroutines (§11.6).

Store the **raw credentials** (cookie header, API key) on the socket: they are re-checked every 15 s and on every authorization decision. Drop TS's `handshake.auth.apiKey` option: browsers use cookies and other clients can send `X-Api-Key` on the upgrade request (§29).

### 11.3 Client events

All payloads are validated strictly (unknown keys rejected). A client event without an `ack` id is ignored, except `logs.unsubscribe`.

| Event | Payload | Behaviour | Ack |
|---|---|---|---|
| `chat.session.subscribe` | `{sessionId: 1–1024 chars}` | Budget operation (in-flight). If the socket already has 100 sessions and this is new → error. Track a pending token per session id so a later unsubscribe or re-subscribe wins. Load the session and authorize (§11.4). If the socket disconnected or the token changed meanwhile, send no ack. Otherwise add the session and ack, **then** emit `chat.session.state` for it. | `{ok:true,data:{sessionId,subscribed:true}}`; errors `{ok:false,error:{code,message}}` with `RATE_LIMITED` "Too many subscription requests", `VALIDATION_ERROR` "Invalid session subscription", `RATE_LIMITED` "Subscription limit reached", `FORBIDDEN` "Access denied", `INTERNAL_SERVER_ERROR` "Subscription failed" |
| `chat.session.unsubscribe` | `{sessionId}` | Budget operation (not in-flight). Remove the pending token and the subscription. | `{ok:true,data:{sessionId,subscribed:false}}` or the same errors |
| `chat.presence.subscribe` | `{sessionId, conversationId: uuid}` | Budget operation; must already be subscribed and still authorized; then `engine.SubscribeConversationPresence` (§12.11). | `{ok:bool}` |
| `chat.sync.acknowledge` | `{sessionId, errorId: uuid}` | Budget operation; subscribed and authorized; then `engine.AcknowledgeHistorySyncError` (§12.10). | `{ok:bool}` |
| `logs.subscribe` | `{sessionId, webhookId}` (each 1–1024) | Budget operation. Replaces the socket's single log subscription (one log viewer per tab). The webhook must belong to the session and the caller must be authorized for the session. | `{ok:true,data:{sessionId,webhookId,subscribed:true}}`; errors `VALIDATION_ERROR` "Invalid log subscription", `FORBIDDEN` "Access denied", `RATE_LIMITED` "Too many subscription requests", `INTERNAL_SERVER_ERROR` "Subscription failed" |
| `logs.unsubscribe` | `{sessionId, webhookId}` | Clears the current log subscription if it matches (or if there is none). | `{ok:true,data:{…,subscribed:false}}` when an ack was requested |

### 11.4 Authorization checks

- `conn.authorize(session)` (TS `authorizeSession`; not `auth.AuthorizeSession` of §20.2, which counts a request): `RecheckUser` with the stored credentials; unauthorized errors mean `false` (not an error); then `canAccessSession`. Any other error is returned: the check could not be completed.
- **An open socket does not spend the API key's rate limit** (§29.7 entry 67). The handshake calls `RequestUser` and counts one request. Every later check (refresh, subscription, delivery) calls `RecheckUser` (§9.5), which reads the current key and owner but does not count. A key over its limit because of HTTP calls keeps its sockets and can still subscribe; a new handshake is refused. The realtime budgets (§11.5) bound what a socket can ask for.
- `socketCanAccess(socket, sessionId)`: the socket must be connected and subscribed; load the session and authorize. If the session does not exist, the credentials are rejected or the caller may not see it, remove the subscription and emit `chat.session.revoked` `{sessionId}`.
- **A check that cannot be completed is not a refusal** (§29.7 entry 71). When a query of a check fails, the answer is no but nothing is revoked: the event is withheld (chat, `app.invalidate` or log), the chat action answers `ok: false`, a new subscription answers `INTERNAL_SERVER_ERROR`, and the socket and its subscriptions stay. The socket's cached answers are dropped, so nothing is delivered until a check works. The periodic refresh below is the retry, at its normal interval, so an outage adds no retries of its own. Without a cached answer, each event queries again, at most four at a time per user. The first refresh that completes revokes what was really lost, then arms `app.resync` (§11.6), because an earlier one would make the client reload from a database that is still down. A failure to load the chat snapshot (§11.8) counts as well. If a check fails while a refresh is running, the next refresh sends another signal. The client therefore reloads up to about 16 s after the database is back; new events can arrive before that. Only the first failure of a socket is logged until it recovers. Queries canceled because the socket closes are not failures.
- **Performance deviation (§29):** cache the result of `RecheckUser` per socket and of `socketCanAccess` per (socket, session) for **5 seconds**. TS re-queried the database for every event and every socket; with the cache a busy session costs at most one check per socket every 5 s, and revocation still propagates within 5 s (plus the 15 s periodic sweep below). A cached `socketCanAccess` is as old as the caller it used, so the two ages do not add up.
- Every 15 s, per socket (skip if a refresh is running or no in-flight slot is free): re-authenticate the stored credentials, bypassing the cache. Rejected → close `4000`. Then re-check every subscribed session (revoking as above) and the log subscription, with the caller that this refresh resolved, not with the cached one: an event can overwrite the cache meanwhile with a lookup that started earlier. One refresh reads the key and its owner once, not once per session. It stops at the first query that fails and keeps the socket.

### 11.5 Budgets (`realtime/limits.ts`)

Port `RealtimeBudget` exactly: per identity, a 10 s window with at most 30 operations, at most 4 in-flight operations, at most 5 connections, identities expire after 60 s idle with no connections and nothing in flight, and at most 10,000 identities (new identities beyond that are refused). Expired identities are swept at most once per 60 s. Guard it with one mutex.

### 11.6 Per-socket goroutines and back-pressure

- **Reader**: reads frames, handles `pong`, dispatches client events. Each event handler runs in its own goroutine **only after** the budget admitted it (the budget bounds concurrency at 4 per user).
- **Writer**: drains a bounded outbound queue (capacity 256) with a 10 s write timeout per frame. A write failure closes the socket.
- **Heartbeat and refresh**: one ticker goroutine (15 s) sends `ping` and runs the authorization refresh.
- **Saturation policy** (TS `requestRealtimeResync`): when a notification cannot get a work slot (app and log), its session's chat queue is full or late (§11.8) or the outbound queue is full, drop it and arm a single 1 s timer that sends `app.resync` `{version:1}` (at most one pending timer per socket). Never queue payloads beyond the bounded channel.
- On close: release the connection slot, cancel the socket context, clear subscriptions.

### 11.7 Server events

| Event | Payload | Emitted when |
|---|---|---|
| `chat.session.state` | envelope of `{sessionId, connected, enabled, syncStatus: idle\|syncing\|error, syncProgress?}` | after subscribe; on `ChatChange.State` |
| `chat.contact.upserted` | envelope `{contact: ContactDTO}` | `ChatChange.ContactID` |
| `chat.message.upserted` | envelope `{message: MessageDTO, source}` | `ChatChange.MessageID` (messages of listed chats only) |
| `chat.media.updated` | envelope `{media: MediaDTO, message: MessageDTO}` | `ChatChange.MediaID` and the message has media |
| `chat.conversation.upserted` | envelope `{conversation: ConversationDTO}` | `ChatChange.ConversationID` |
| `chat.conversation.deleted` | envelope `{conversationId, deletedAt}` | `ChatChange.DeletedConversation` |
| `chat.typing` | envelope `{conversationId}` | `ChatChange.Typing` |
| `chat.translation.updated`, `chat.translation.settings`, `chat.translation.original`, `chat.translation.transcript` | envelope (§9.10) | `ChatChange.ForUser`; only to cookie sockets of that user |
| `chat.session.revoked` | `{sessionId}` | authorization lost |
| `app.invalidate` | `{version:1, eventId: uuid, resource, sessionId, webhookId: string\|null, deleted: bool}` | `AppInvalidation` (§11.8) |
| `app.resync` | `{version:1}` | saturation (§11.6, §11.8); access checks work again after a failure (§11.4) |
| `logs.entry` | `{version:1, type:"webhook-log.created", data: WebhookLogDTO}` | new webhook log for the socket's log subscription, if still authorized |
| `logs.revoked` | `{sessionId, webhookId}` | log subscription lost authorization |

The chat envelope is `{version:1, eventId: uuid v4, occurredAt: ISO-8601 ms, sessionId, data}`. Emit order for one `ChatChange` is fixed: state, contact, message, media, conversation.

### 11.8 Publishers

**Chat publisher** (TS `realtime/publisher.ts`): when a socket is subscribed to `change.SessionID`, put the change in that session's queue. One worker per session takes the changes in order. When 256 changes wait, or the oldest one has waited 5 s, drop all but the newest and send every subscribed socket a resync. Chat changes take no work slot (§29.7, row 75). `Typing`, `DeletedConversation` and `ForUser` changes only need `socketCanAccess`; otherwise load the snapshot **once per change**, shared by all subscribed sockets, at most 4 loads at once: the conversation DTO with its current last message (§29.7, row 74; a conversation without messages is sent only when `MessagesPruned` is set), the contact row, and the message (row id, listed chats only) with its media; then, for all sockets at the same time, check access and emit in the order above. The load runs on the hub's context, not on that of one socket, with a deadline of 5 s, like each query of the access check. If it fails, every subscribed socket counts a failed check (§11.4). `httpapi.New` connects the loader to the chat store given to `WithChat`.

**App publisher** (TS `realtime/app-publisher.ts`): for each socket: take a work slot (else resync); resolve the principal (cached ≤ 5 s); skip when there is none, when the user is neither admin nor `OwnerID`, when a session-scoped key's session differs, or when `Origin` names this socket and its user (the originating tab already updated its UI). Then emit `app.invalidate` with a fresh `eventId`.

**Log publisher** (TS `realtime/logs.ts`): on `WebhookLogCreated` for the socket's current log subscription, take a work slot (else resync), re-check authorization and that the webhook still belongs to the session, then emit `logs.entry` or `logs.revoked`.

### 11.9 Tests

`internal/realtime` tests use `httptest.Server` and a real `coder/websocket` client: handshake accepted/unauthorized/rate-limited (assert close codes and frames), subscribe/unsubscribe acks, the 100-session limit, origin rejection, query-credential rejection, the ping/pong timeout, server disconnect on revoked credentials, resync on a full queue, database failures during a refresh, an event, a chat action and a subscription (nothing revoked or delivered, resync after recovery, real revocations still applied), the event ordering for a `ChatChange`, a snapshot load that fails, panics or hangs, an access check that hangs, a chat queue that is full or late, busy sessions next to a quiet one, and a burst of changes with five tabs open. `internal/httpapi` tests the real loader: a message stored through the chat store reaches a socket of the server that `New` builds, with the same data as the HTTP response.
---

## 12. WhatsApp engine (whatsmeow)

Reference: `server/src/services/whatsapp.ts` (TS `WhatsappService`), `lib/whatsapp-session.ts` (TS `WhatsappSession`), `lib/whatsapp-media-download.ts`, `lib/jid-creator.ts`, `lib/chat-history-sync.ts`, `lib/chat-presence.ts`, `lib/chat-contact-enrichment.ts`, `lib/whatsapp-contact-identity.ts`, and whatsmeow's `client.go`, `connectionevents.go`, `message.go`, `qrchan.go`, `call.go`, `mediaretry.go`.

The engine owns one whatsmeow client per enabled session, translates whatsmeow events into the TS behaviour (persistence through the chat store, realtime changes, webhook events), and exposes the WhatsApp actions the REST, chat and MCP layers call. It is the only package that imports `go.mau.fi/whatsmeow` outside of `internal/wa/normalize` (which needs the protobuf types).

### 12.1 Package layout

```
internal/wa/
├── engine.go        # Engine: runtime map, Start/Stop, lookups, lifecycle entry points (TS WhatsappService)
├── runtime.go       # Runtime: per-session state machine and its mutex (TS WhatsappSession)
├── client.go        # whatsmeow client construction and settings (§12.5)
├── device.go        # device store mapping and orphan cleanup (§12.4)
├── devicestore.go   # whatsmeow's stores, adapted to what PostgreSQL refuses (§12.4)
├── identitychange.go # deletes the old sessions of a contact who installed WhatsApp again (§12.4)
├── sessionmove.go   # the move of a contact's encryption sessions from the phone number to the LID (§12.4)
├── pairing.go       # QR channel loop and PNG rendering (§12.6)
├── lifecycle.go     # connection events → status, persistence, webhooks (§12.7)
├── dispatch.go      # the single event handler and its routing table (§12.9)
├── history.go       # history sync: stored queue, download, import and progress (§12.10)
├── presence.go      # presence, typing, presence subscriptions (§12.11)
├── calls.go         # call events, reject, message-on-call (§12.12)
├── download.go      # media download with retry receipts (§12.13)
├── actions.go       # profile, contacts, blocklist, privacy (§12.15)
├── groups.go        # group actions and GroupDTO (§12.15)
├── send.go          # low-level send primitives used by §15
├── ports.go         # interfaces the engine needs: MessageSink, Forwarder, SessionStore, Publisher
├── jidutil/         # JID helpers + JidCreator port (§12.14); no whatsmeow client dependency
└── normalize/       # §13: Envelope, raw_content codec, normalizer, webhook payload builders
```

### 12.2 Engine API

`wa.Engine` is a concrete type created once in `internal/app`. Callers depend on small interfaces they define themselves (for example `sessions` defines `type engine interface{ Connect(...); Logout(...) }`), which keeps tests free of whatsmeow.

```go
type Engine struct { /* mu sync.RWMutex; runtimes map[string]*Runtime; deps; root ctx; wg */ }

// Startup / shutdown (§12.16)
func (e *Engine) Start(ctx, serving context.Context) error // load sessions (archived=false), connect the enabled ones in the background until serving ends
func (e *Engine) Stop(ctx context.Context)               // Disconnect() every client, wait for handlers

// Lifecycle, used by internal/sessions (§14.10)
func (e *Engine) Load(ctx context.Context, s SessionRow, cfg SessionConfig) (*Runtime, error) // idempotent: reuse an existing runtime
func (e *Engine) Connect(ctx context.Context, sessionID string) (*Runtime, error)              // TS connectSession
func (e *Engine) WaitForQR(ctx context.Context, sessionID string, max time.Duration) *string  // returns early on QR or open; nil on timeout
func (e *Engine) Logout(ctx context.Context, sessionID string) error                           // TS logoutSession (remote logout + local cleanup)
func (e *Engine) Unload(ctx context.Context, sessionID string, mode UnloadMode) error          // Disable / Delete (§12.7 table)
func (e *Engine) Archive(ctx context.Context, sessionID string, mark func(context.Context) error) error // mark writes the archived row
func (e *Engine) Reconfigure(sessionID string, cfg SessionConfig, displayName string)          // config edits apply to the running runtime

// Read-only state, used by guards, DTOs and realtime
func (e *Engine) Info(sessionID string) (RuntimeInfo, bool) // status, qr, qrBase64, jid, jidAlt, profilePictureUrl
func (e *Engine) IsConnected(sessionID string) bool          // status == "open" (RequireConnectedSession)
func (e *Engine) QRCodeBase64(sessionID string) *string      // only while status == "connecting" (TS getSessionQrCode)
func (e *Engine) SyncState(sessionID string) SyncState       // {SyncStatus, SyncProgress}; idle when no runtime
func (e *Engine) AcknowledgeHistorySyncError(sessionID, errorID string)
func (e *Engine) SubscribeConversationPresence(ctx context.Context, sessionID, conversationID string) (bool, error)
func (e *Engine) RefreshProfilePicture(ctx context.Context, sessionID string) error // §12.15; hourly job (§22); no runtime → error "Session not found"

// Live connection handle for actions (§12.15, §15). Errors: 409 SESSION_NOT_ENABLED / SESSION_NOT_CONNECTED.
func (e *Engine) Conn(sessionID string) (*Conn, error)
```

`Conn` wraps the runtime and its current client generation. Every action method on `Conn` re-checks that the generation is still current before and after the network call, so a logout in the middle of an action never writes stale state.

**Ports** (`ports.go`), implemented elsewhere and injected:

```go
type MessageSink interface { // implemented by internal/chat (§14.2)
    StoreMessage(ctx context.Context, sessionID string, env *normalize.Envelope, src events.Source, ownJID, clientRequestID string) (*chat.StoredRef, error)
    UpdateMessage(ctx context.Context, sessionID string, key normalize.Key, u chat.MessageUpdate, ownJID string) error
    StoreReaction(ctx context.Context, sessionID string, target normalize.Key, r chat.Reaction) error
    DeleteChatMessages(ctx context.Context, sessionID, jid string) error
    StoreContacts(ctx context.Context, sessionID string, cs []chat.ContactInput) (chat.BatchResult, error)
    StoreChatSummaries(ctx context.Context, sessionID string, cs []chat.ChatSummary) (chat.BatchResult, error)
    EnrichContactPhones(ctx context.Context, sessionID string, lookup chat.PhoneLookup, lids []string) error
    ClearSessionMessages(ctx context.Context, sessionID string) error
    FindRawMessage(ctx context.Context, sessionID, waMessageID, chatJID string) (*normalize.Envelope, error) // TS findLegacyMessage + rawContent
}
type Forwarder interface { Forward(sessionID, event string, payload any) } // §17.3; never blocks
type SessionStore interface { /* status/jid/device/profile-picture updates on wa_sessions, send-history insert, history batches (§12.10) */ }
```

(`chat.StoredRef` is `{ID, ConversationID, MessageID}`: the row identity that `webhookMessage` needs, §13.12.) To avoid an import cycle, the small value types above live in `internal/chat/types.go`, which imports nothing from `wa`.

### 12.3 Runtime state

One `Runtime` per loaded session. Fields (guarded by `mu sync.Mutex` unless noted):

| Field | TS | Notes |
|---|---|---|
| `id`, `userID`, `displayName`, `enabled`, `cfg` | constructor args | `cfg` is the `wa_configs` row |
| `status` | `_status` | `"connecting" \| "open" \| "close"` |
| `qrCode`, `qrCodeBase64` | `_qrCode`, `_qrCodeBase64` | raw QR string and PNG base64 (no `data:` prefix) |
| `qrCount` | `_qrRetries` | §12.6 |
| `jid`, `jidAlt` | `_jid`, `_jidAlt` | own phone JID and own LID, both non-AD |
| `profilePictureURL` | `_profilePictureUrl` | |
| `client`, `gen` | `client` | `gen` increments every time a client is created or dropped; handlers capture it (TS `client !== this.client`) |
| `markedForDeletion` | same | set by delete, disable and archive when they drop the runtime; all handlers become no-ops and no dial starts |
| `queued` | n/a | no dial runs yet, because the session waits for its turn in the startup (§12.16) or for the pause after a failed dial (§12.7); `status` is `connecting`. The first connect, logout, archive, disable or delete clears it |
| `logout` | `logoutTask` | `*logoutOp{done chan struct{}; err error}`: only one logout, disable, archive or delete runs at a time, and it alone logs out, disconnects and deletes the client; the others wait for it. A temporary ban also closes and deletes the client, but only when none of them has taken it, and they wait for the ban through `pending` |
| `history`, `loginGen` | `historySync` | the import of the current login, `nil` until its first dial or batch, with its own mutex; clients with a `gen` before `loginGen` belong to a login that has ended (§12.10) |
| `calls` | Baileys `callOfferCache` | §12.12 |
| `pending sync.WaitGroup` | `pendingEvents` | in-flight handler work and goroutines spawned by handlers, including the history worker |

Rules:

- Never hold `mu` across a whatsmeow call, a DB call or any I/O. Copy what you need, release, act, then re-acquire and re-check `gen`, `markedForDeletion` and `logout` before writing state.
- `persist(ctx, update)` (TS `updatePersistentSessionData`) writes `wa_sessions` only when `!markedForDeletion`, then publishes `AppInvalidation{Resource: sessions, SessionID, OwnerID: userID}` with no origin. A second mutex, `saveMu`, is held from reading the state until it is stored, so that a slow write cannot land after a newer one. Lock it before `mu`.
- Check `gen` and add to `pending` in one `mu` section. Whoever waits for `pending` first changes, under `mu`, what that check reads.
- Disabled sessions get no runtime (TS: "we don't want to waste memory on disabled sessions"). `Info` for a session without a runtime returns `ok=false`; DTO code then uses the DB `status`.

### 12.4 Device store mapping

- whatsmeow stores devices in its own tables keyed by the full device JID (`user:device@server`). `wa_sessions.device_jid` links a session to its device. It is set from `cli.Store.ID.String()` when `events.PairSuccess` arrives and cleared (NULL) whenever the device is logged out or deleted.
- Loading: if `device_jid` is set, `container.GetDevice(ctx, jid)`; if that returns `nil` (device row gone), clear `device_jid` and fall back to `container.NewDevice()` (a fresh, unpaired device: the session shows a QR again).
- **Orphan cleanup at startup** (before any client connects and before a session can be created or connected, so that a new pairing cannot look like an orphan): `container.GetAllDevices(ctx)`, and for every device whose `ID.String()` is not referenced by any `wa_sessions.device_jid`, call `device.Delete(ctx)` and log info `Deleted orphan WhatsApp device`. Orphans come from crashes between pairing and persistence, or from sessions deleted while offline.
- Never expose `device_jid` in any DTO, log line or webhook.
- **Text that PostgreSQL refuses in whatsmeow's tables** ([#80](https://github.com/benalexb/zappaz-go/issues/80)). whatsmeow writes a list in one transaction or one statement and in most places only logs the error, so one bad entry lost the whole list. `deviceContainer.attach` replaces the stores of each device that is opened, and `PutDevice` does it for one that has just paired, because whatsmeow sets the stores there. The rules are those of §14.2:
  - Names get U+FFFD: contact names, push names, business names, redacted phone numbers, and our own push name, business name and platform in the device row. whatsmeow compares the cleaned name with the stored one, so there is one `events.PushName` for each change. The event has the name as WhatsApp sent it.
  - A list goes on without the entries whose identifier PostgreSQL refuses: message secrets, LID mappings, contacts, redacted phone numbers, privacy tokens and Signal sessions. The same goes for the queries for many sessions or many LIDs at once, because an error there stops a message for the whole group. One log line per list says how many entries were left out.
  - A call for a single identifier (a session, an identity, a sender key, a chat setting, one message secret, a lookup) is passed on. It fails and loses nothing else. Bytes are never touched.
- `PutPrivacyTokens` gets one token for each contact, the newest. A history batch has two when the contact has a phone number chat and a LID chat, and PostgreSQL refuses an `INSERT … ON CONFLICT` that has the same row twice.
- whatsmeow adds a LID mapping to its cache before the transaction commits, and does not write a mapping that is in the cache. After any failed write, `lidMap` therefore goes on with an empty cache, which fills itself from the table. All devices share it.
- **The move from the phone number to the LID** ([#82](https://github.com/benalexb/zappaz-go/issues/82)). whatsmeow moves the sessions, identity keys and sender keys of a contact to the LID when a message first needs them (`MigratePNToLID`), and goes on with the LID also when that failed. Its own method counts the contact as moved before the transaction commits, and replaces what is under the LID. `deviceStore.MigratePNToLID` calls it with these differences:
  - A move that fails for a passing reason is repeated once at once, so that a connection that was cut does not cost the message. If that fails too, or the caller has gone, the next message that needs the contact tries again. After a success, or an error that will not pass, the contact is skipped until the next connect. The same goes for a contact with nothing to move, which takes one query.
  - Two callers for the same contact wait for each other. Other contacts do not wait.
  - When the same device of the contact has a session or a sender key under both addresses, both are kept in one record, up to the limits of libsignal (a session has 40 previous states, a sender key has 5). The one of the LID stays the one in use. Of the same sender key under both addresses, the earlier state stays, because it can read what the later one can and what is still on its way. Of a key of our own the later one stays, so that no message key is used twice.
  - A message changes only the state in use of a stored session (`deviceStore.PutSession`). libsignal's Go version also changes the states that it tried before the one that fits, and with two sessions in one record that happens each time the contact changes from one to the other. Neither side could then read the other until WhatsApp's retry made a new session.
  - When the device has different identity keys under the two addresses, the one of the LID stays, and the session and the identity key of the phone number are deleted.
  - Joining the records and whatsmeow's move are one transaction, and the rows under both addresses are locked in it.
- **A contact who installs WhatsApp again** ([#90](https://github.com/benalexb/zappaz-go/issues/90)). WhatsApp sends a notice that the identity key has changed. whatsmeow then deletes the sessions and identity keys of the user in the notice, but only under `user:…`, and since the move they are under `user_1:…`. So `dropOldSessions` handles `events.IdentityChange`:
  - It deletes the sessions and identity keys under the phone number and under the LID, whichever of them the notice names. The next message then gets new keys from the server.
  - A notice for the phone of a contact concerns the contact's linked devices too, because a new installation ends them. A notice for a linked device concerns only that one. A notice for our own phone is ignored.
  - A device whose identity key we first stored after the time of the change is left out, because the contact goes on with that session. whatsmeow handles notices and messages in different goroutines, and WhatsApp can send a notice twice. `deviceStore.PutIdentity` notes each new key: for a message of the contact with WhatsApp's time of that message (`PutBufferedEvent`), for keys that we fetched with our own clock plus one minute. The notes are in memory only, so a notice that comes after a restart can still delete a new session.
  - The rows are deleted one at a time and only with the key that was read, and no Go lock is held during a query. A message to a group changes many sessions in one transaction, in any order, and would otherwise fail with a deadlock.
  - Not covered: a send that has read the old session before the notice stores it again afterwards. WhatsApp's retry repairs that, as before.
  - It waits for a move of the same contact. Sender keys stay: the contact sends new ones with the next group message.

### 12.5 Client construction

Verified code (from the compile probe), with the settings this app needs:

```go
func (e *Engine) newClient(ctx context.Context, rt *Runtime, deviceJID *types.JID) (*whatsmeow.Client, error) {
    var device *store.Device
    if deviceJID != nil {
        d, err := e.container.GetDevice(ctx, *deviceJID)
        if err != nil {
            return nil, fmt.Errorf("load whatsmeow device: %w", err)
        }
        device = d // may be nil: §12.4
    }
    if device == nil {
        device = e.container.NewDevice()
    }
    cli := whatsmeow.NewClient(device, logging.WhatsmeowLogger(rt.id)) // §23 adapter, "Client" module
    cli.SetMediaHTTPClient(e.mediaHTTP)      // outbound.MediaHTTPClient(), one shared instance (§18.3)
    socket := outbound.WhatsAppSocketHTTPClient(20 * time.Second) // §18.3
    cli.SetWebsocketHTTPClient(socket)       // logged-in devices
    cli.SetPreLoginHTTPClient(socket)        // pairing
    cli.BackgroundEventCtx = ctx             // the connection's context, which ends with the connection (§12.7)
    cli.EnableAutoReconnect = true
    cli.InitialAutoReconnect = true          // only effective once paired (autoReconnect returns early when Store.ID == nil)
    cli.SynchronousAck = true                // ack after our handler commits (§3)
    cli.EnableDecryptedEventBuffer = true    // a failed handler can be replayed without re-decrypting
    cli.UseRetryMessageStore = true
    cli.AutomaticMessageRerequestFromPhone = true
    cli.ManualHistorySyncDownload = true     // the engine stores the notification and downloads the batch (§12.10)
    cli.GetMessageForRetry = rt.messageForRetry // §12.8: raw_content lookup
    cli.AutoReconnectHook = rt.onReconnectFailed // §12.7
    osName := rt.cfg.ClientConnectionName      // default "ZappaZ"
    fullSync := rt.cfg.SyncFullHistory
    cli.GetClientPayload = func() *waWa6.ClientPayload { // TS browser: [clientConnectionName, 'Chrome', release()]
        payload := cli.Store.GetClientPayload()
        reg := payload.GetDevicePairingData()
        if reg == nil {
            return payload
        }
        var props waCompanionReg.DeviceProps
        if err := proto.Unmarshal(reg.GetDeviceProps(), &props); err != nil {
            return payload
        }
        props.Os = proto.String(osName)
        props.PlatformType = waCompanionReg.DeviceProps_CHROME.Enum()
        props.RequireFullSync = proto.Bool(fullSync)
        if raw, err := proto.Marshal(&props); err == nil {
            reg.DeviceProps = raw
        }
        return payload
    }
    gen := rt.nextGen(cli)
    cli.AddEventHandlerWithSuccessStatus(func(evt any) bool { return rt.handle(gen, evt) }) // §12.9
    return cli, nil
}
```

- Device props only matter during pairing (that is when `DevicePairingData` is sent). Changing `clientConnectionName` or `syncFullHistory` on a paired session takes effect at the next pairing, exactly as with Baileys.
- Call `cli.SetMediaHTTPClient(outbound.MediaHTTPClient())` right after `NewClient` (§16.5, §18.3). whatsmeow builds media URLs from a host list plus the message's `directPath`, so a crafted `directPath` could otherwise redirect a download to an internal address. The engine also validates `directPath` before every download (§16.5).
- whatsmeow does not limit the time until the websocket is open, so a server or a proxy that accepts the connection and stays silent would hold one of the 4 startup connects (§12.16) for good. `outbound.WhatsAppSocketHTTPClient` gives up after 20 s in all (name lookup, connection, proxy, TLS and the answer to the upgrade), the time whatsmeow gives the noise handshake that follows. whatsmeow treats it like any failed dial: it logs it and, for a paired device, tries again in the background.
- One `sqlstore.Container` for the whole process, on the shared `*sql.DB` (created in `wa.Open`; the startup has upgraded its tables, §7.5). `deviceContainer` (`wa/devicestore.go`) wraps it.

### 12.6 Pairing and QR

When the device is unpaired (`cli.Store.ID == nil`):

1. Set status `connecting` (persist; publish), reset `qrCount` and the QR fields.
2. `qrChan, err := cli.GetQRChannel(ctx)` **before** `cli.Connect()`. `whatsmeow.ErrQRStoreContainsID` means the device is already paired: skip the QR loop. `ErrQRAlreadyConnected` is a bug (we never connect twice): log error.
3. `cli.Connect()`. On error: status `close`, `disconnectedAt = now`, forward `connection.update` close with the error (statusCode `null`, reason `"connect_failed"`), and stop. No automatic retry for an unpaired device: the user presses "Conectar" again. A paired one dials again later (§12.7).
4. Consume `qrChan` in a goroutine tracked by `rt.pending`:

| Item | Action |
|---|---|
| `item.Event == whatsmeow.QRChannelEventCode` | `qrCount++`. If `qrCount > 6` (initial code + `QR_MAX_RETRIES` 5): treat as timeout (below). Otherwise render the PNG, store `qrCode`/`qrCodeBase64`, publish a sessions invalidation (TS does this per code), and forward `connection.update` `{connection:"connecting", qr:<raw code>, isNewLogin:false, lastDisconnect:null}`. |
| `QRChannelSuccess` | Nothing here; `events.PairSuccess` does the work. |
| `QRChannelTimeout` (or the 7th code) | `cli.Disconnect()`, drop the client (`gen++`), status `close`, `disconnectedAt = now`, **clear** `qrCode`/`qrCodeBase64` (TS left a stale QR; §29), persist, forward `connection.update` close with `{statusCode:408, reason:"qr_timeout"}`. |
| `QRChannelEventError` / other errors (`QRChannelClientOutdated`, `QRChannelScannedWithoutMultidevice`, `QRChannelErrUnexpectedEvent`) | Same as timeout, with `reason` = the item's event string and `statusCode: null`; log warn. |
| `item.PasskeyRequest != nil` or `*events.PairPasskeyRequest` (WhatsApp asks the companion to confirm with the phone's passkey) | Not supported (no WebAuthn flow, §1.2, §30). Same as timeout, with `reason: "passkey_required"` and `statusCode: null`; log warn `WhatsApp requested passkey confirmation; pairing with passkeys is not supported`. |

**PNG rendering** (TS `qrcode.toDataURL(qr, {margin:3, scale:4, errorCorrectionLevel:'H', color: black on white})`): `qrcode.New(code, qrcode.Highest)`, `q.DisableBorder = true`, take `q.Bitmap()`, draw it into a `image.Paletted` (black/white palette) with a **3-module** white margin on every side and **4 pixels per module**, encode with `image/png`, then standard base64 without a `data:` prefix (TS `cleanBase64String`). Unit-test the output size: `(modules + 6) × 4` pixels square.

**Pairing success** (`*events.PairSuccess`): persist `device_jid = evt.ID.String()`; clear the QR fields; forward `connection.update` `{connection:"connecting", qr:null, isNewLogin:true, lastDisconnect:null}`. whatsmeow then reconnects by itself and `events.Connected` follows.

`Engine.WaitForQR(ctx, id, 30*time.Second)` (TS `waitUntil` in create/update/connect): waits on a per-runtime notification channel (closed and replaced on every state change) until `qrCodeBase64 != nil` or status is `open`, the context ends, or 30 s pass. It returns the QR (or nil). TS polled without a ceiling in one path and could hang the request; Go always returns (§29).

### 12.7 Connection lifecycle

Every row below ends with "publish `ChatChange{State}`" (TS `processSessionEvent` publishes the session state for every `connection.update`) and, where a `connection.update` is forwarded, also the global-webhook rule in §17.7.

**`connection.update` payload** (new stable shape, §17.6):

```json
{"connection":"connecting|open|close","qr":"<raw>|null","isNewLogin":false,
 "lastDisconnect":null | {"statusCode":401|null,"reason":"logged_out","date":"2026-12-01T12:00:00.000Z"}}
```

| whatsmeow event | Status / persistence | Forwarded `connection.update` | Then |
|---|---|---|---|
| `*events.Connected` | status `open`; `connected_at = now`; `disconnected_at = NULL`; `jid = cli.Store.ID.ToNonAD().String()`; runtime `jid`, `jidAlt = cli.Store.LID.ToNonAD().String()` (when not empty); persist. (whatsmeow resets `AutoReconnectErrors` itself on connect success.) | `{connection:"open"}` | `refreshProfilePicture` (§12.15) in a tracked goroutine; `cli.SendPresence(ctx, available)` when `markOnlineOnConnect`, else `unavailable` (Baileys does the same); ignore `whatsmeow.ErrNoPushName` (push name not synced yet). |
| `*events.Disconnected` (remote drop; whatsmeow will auto-reconnect) | status `close`, `disconnected_at = now`, persist; then immediately status `connecting`, persist | close `{statusCode:428, reason:"connection_closed"}`, then `{connection:"connecting"}`, unless the session is open again by then | Baileys emitted the same close → connecting pair when it recreated the socket. |
| `*events.KeepAliveTimeout` | none | none | log debug; whatsmeow handles it. |
| `*events.StreamReplaced` (another client took the session) | status `close`, `disconnected_at = now`; keep device and messages | close `{statusCode:440, reason:"replaced"}` | No reconnect (§29: TS reconnected on 440 and fought the other client). |
| `*events.LoggedOut` with `Reason == ConnectFailureLoggedOut` (401) or `!OnConnect` (device removed from the phone) | full logout: `completeLogout(remote=true)` below | close `{statusCode:401, reason:"logged_out"}` | whatsmeow already deleted its device rows. |
| `*events.LoggedOut` with reason 403 (`MainDeviceGone`) or 406 (`UnknownLogout`) | status `close`; `jid`, `connected_at`, `device_jid` = NULL; `disconnected_at = now`; **keep messages** | close `{statusCode:403\|406, reason:"locked"\|"banned"}` | No reconnect (TS `preventReconnectCodes`). |
| `*events.TemporaryBan` (402) | as the 403/406 row, and also `cli.Store.Delete(ctx)` (TS `clearCache` wiped the auth state) | close `{statusCode:402, reason:"temporary_ban"}` | No reconnect. Log warn with `evt.Code` and `evt.Expire`. |
| `*events.ClientOutdated` (405) | status `close`, `disconnected_at = now` | close `{statusCode:405, reason:"client_outdated"}` | No reconnect; log **error** `WhatsApp rejected the client version; update whatsmeow` (§30). |
| `*events.ConnectFailure` (other reasons; whatsmeow disables auto-reconnect for them) | status `close`, `disconnected_at = now` | close `{statusCode:<reason>, reason:"connect_failure"}` | No reconnect; log warn. |
| `*events.StreamError`, `*events.KeepAliveRestored`, `*events.OfflineSyncPreview`, `*events.OfflineSyncCompleted` | none | none | log debug. |
| `AutoReconnectHook(err)` (a reconnect attempt failed) | none | none | Cap the linear whatsmeow back-off: `if cli.AutoReconnectErrors > 30 { cli.AutoReconnectErrors = 30 }` (≤ 60 s between attempts). Return `false` when the runtime is stopping, marked for deletion or logging out, or no longer uses this client (`gen`); `true` otherwise. |

**`completeLogout(remote bool)`** (TS `completeLogout`), run through the shared `logout` operation so concurrent callers wait for the same result:

1. If `!remote` and a client exists: `cli.Logout(ctx)` (tells WhatsApp to unlink the device). Its error is returned to the caller **after** local cleanup finishes (local state must not stay half-logged-out).
2. Drop the client (`gen++`), end its context, then `cli.Disconnect()`. The order matters. After a failed attempt whatsmeow reconnects in the background, and an attempt that is about to start undoes a `Disconnect`. Once the context has ended, whatsmeow opens no connection, and `Disconnect` waits for one that it was opening, so that it does not read the device while step 5 deletes it.
3. status `close`, `profilePictureURL = nil`; persist `{status:"close", jid:NULL, profile_picture_url:NULL, connected_at:NULL, disconnected_at:now, device_jid:NULL}`.
4. Wait for `rt.pending` (in-flight handlers of the old generation, and the history worker, whose download or import has just been cancelled, §12.10). If `remote`, then forward the close `{statusCode:401, reason:"logged_out"}`: after the last event of those handlers, and before the cleanup of the next steps. A logout that somebody requested here forwards nothing.
5. Delete the device if it still exists (`cli.Store.Delete(ctx)`; ignore "not found"). Without a client, delete the stored `device_jid` from the device table and log warn `Deleting a WhatsApp login without unlinking the device; it may stay listed on the phone`.
6. `sink.ClearSessionMessages(ctx, id)` (TS `clearSessionMessages`: wipes the session's chat data, §14.10).

**Unload modes** (used by `internal/sessions`, TS `updateSession`/`archiveSession`/`removeSession`):

| Mode | Steps |
|---|---|
| `Disable` (admin sets `enabled=false`) | `Logout` (full, like TS), then remove the runtime from the map, before another caller can start a dial or a logout on it. A disable during another logout waits for that one, even when the request ends, and then cleans up again. `sessions.Update` passes a context that ends 5 s after the request, so that the device can still be unlinked (§14.10). |
| `Archive` (its own method, `engine.Archive`) | `Logout` (full) in any status, then mark the row archived, then remove the runtime. A session without a runtime gets one from its row for this, so that its data is cleared too and a connect cannot dial meanwhile. A failed unlink is logged. A failure to save the row, delete the device, clear the data or mark the row is returned: an enabled session keeps its runtime, closed, and `device_jid` stays while the device exists, so a retry or a restart can finish. Once the data is gone, the row is marked even if the request has ended (§29.7, entry 62). |
| `Delete` (TS `prepareForDeletion`) | wait for a running logout, disable, archive or delete, like `Disable`, and hold the `logout` operation until the end; if a client exists and status is not `close`, `cli.Logout(ctx)` (log warn `Remote logout failed during session deletion` on error and continue); step 2 of `completeLogout`; wait for `pending`; delete the device (without a client, the stored `device_jid`), and log the warning of step 5 when nothing could unlink it; store the closed state, which keeps `device_jid` only when its device could not be deleted; set `markedForDeletion` and remove the runtime. A login that an earlier logout or ban could not delete is tried again here, and so is one left by the operation that the delete waited for, even when that one removed the runtime. After a disable that had already finished, the login stays until the next startup. A session without a runtime only gets its stored device deleted. `sessions.Remove` disables the row before all this, and after it deletes the data and unloads once more (§14.10). |

**Failed dials.** A dial fails when the client cannot be opened or when `cli.Connect()` returns an error. whatsmeow repeats a first connection by itself only after network errors and HTTP 408 and 500 to 504, so this includes HTTP 403 and 429 to the websocket request. Forward close `{statusCode:null, reason:"connect_failed"}`. Set `close`. A paired session then becomes `connecting` and `queued`, forwards `connecting`, and dials again after 1 min. The pause doubles with each failed dial, up to 1 h, plus a random part of up to half of it. After 10 repeats that fail, the session is `close`. A connect during the pause dials at once and starts the count again. A logout, archive, disable, delete, the shutdown signal and `Stop` prevent that dial. An archive whose request ended during a failed dial does not: the session is still intact. The events of the table above that end a connection are never repeated.

**`connectSession`** (TS `connectSession`): runtime exists and is `connecting` → return it, unless it still waits for its turn in the startup (§12.16) or for the pause after a failed dial (above), and then it connects now; `open` → 400 `SESSION_ALREADY_CONNECTED` "Session is already connected"; otherwise reuse the existing runtime (or create one) and start the connect sequence. TS created a duplicate runtime object here; Go reuses (§29). A `close` that keeps its client (stream replaced, client outdated, connect failure) does not block the connect: the old client is disconnected and dropped (`gen++`), then a new one is opened. Those rows keep the client until then so a logout or delete can still remove the device. A connect while a logout, archive, disable or delete is running dials nothing. It waits for that one, 30 s at most, then reads the row again and connects when the session is still enabled. When the time is up or the server stops, it answers 503 `SESSION_LOGGING_OUT`; for a row that is already disabled it answers `SESSION_NOT_ENABLED` without waiting. `Load` does not wait and does not dial then. A connect, and `Load` for a session that was created or enabled, reads the row again after it adds the runtime. It answers 400 `SESSION_NOT_ENABLED` when an archive, a disable or a delete finished meanwhile, or `SESSION_NOT_FOUND` when the row is gone. One that finishes after that read has marked the runtime, so the connect does nothing. The first dial of a runtime loads the session's webhooks before it opens a client, whichever call added the runtime, and removing the runtime waits for that load and then unloads them. A logout, archive or delete that starts while a connect is dialing waits for that dial to return, then logs out or drops the client it opened. When its context ends first, what a logout, disable or delete does depends on the dial. While it prepares the client, they go on without it, and the dial then drops that client without connecting it. While the client connects, they still wait, because whatsmeow's `Logout` needs the lock that `Connect` holds; then they close that client for good, even when the attempt failed and whatsmeow is trying again. A logout, archive, disable or delete that panics still ends its operation: the next one can run, and one that was waiting gets an error.

### 12.8 Envelope and `raw_content`

whatsmeow delivers messages as `*events.Message` (`Info` + `Message`), and history as `*waWeb.WebMessageInfo`. Baileys used `WAMessage` = `WebMessageInfo` everywhere. The normalizer (§13), the chat store (§14) and `raw_content` all work on one canonical type:

```go
// internal/wa/normalize/envelope.go
type Envelope struct {
    Info           *waWeb.WebMessageInfo // Key, Message, MessageTimestamp, Status, PushName, stubs, reactions, receipts, pollUpdates…
    RemoteJIDAlt   string                // Baileys key.remoteJidAlt (proto MessageKey has no such field)
    ParticipantAlt string                // Baileys key.participantAlt
    AddressingMode string                // "pn" | "lid" | ""  (Baileys key.addressingMode)
}
type Key struct{ RemoteJID, RemoteJIDAlt, ID, Participant, ParticipantAlt, AddressingMode string; FromMe bool }
func (e *Envelope) Key() Key
```

**Building an envelope:**

| Source | Mapping |
|---|---|
| live `*events.Message` | `Key{RemoteJID: Info.Chat.String(), FromMe: Info.IsFromMe, ID: Info.ID, Participant: Info.Sender.ToNonAD().String() only when Info.IsGroup}`; DMs: `RemoteJIDAlt = Info.SenderAlt` when inbound, `Info.RecipientAlt` when `IsFromMe`; groups: `ParticipantAlt = Info.SenderAlt`; `AddressingMode = string(Info.AddressingMode)`; `Message = evt.RawMessage` with **only** `DeviceSentMessage` unwrapped (`if dsm := raw.GetDeviceSentMessage().GetMessage(); dsm != nil { msg = dsm }`), because Baileys unwrapped only that at decrypt time and the normalizer unwraps the rest (§13.3); `MessageTimestamp = uint64(Info.Timestamp.Unix())`; `PushName = Info.PushName` when non-empty. Use `evt.SourceWebMsg` when it is non-nil (messages re-delivered from history) instead of building one. |
| history (`HistorySyncMsg.GetMessage()`) | use the `*waWeb.WebMessageInfo` as is; `RemoteJIDAlt` = the conversation's `GetPnJID()` when the chat id is a LID, or `GetLidJID()` when it is a phone JID. |
| our own sends (§15) | `Key{RemoteJID: to.String(), FromMe: true, ID: resp.ID}`, `Message` = what we sent, `MessageTimestamp = resp.Timestamp.Unix()`, `Status = WebMessageInfo_PENDING` (1). TS stored and returned Baileys' send result in this exact shape. |

JID strings use whatsmeow's `JID.String()` on **non-AD** JIDs (`ToNonAD()`), and `Participant` too, as Baileys' `cleanMessage` does: one person can write from several devices. A history message of a group has its author in `WebMessageInfo.participant`, so `Envelope.Key()` uses that when the key has none.

**`raw_content` JSON** (one format, versioned):

```json
{"v":1,
 "key":{"remoteJid":"…","remoteJidAlt":"…","fromMe":false,"id":"…","participant":"…","participantAlt":"…","addressingMode":"pn"},
 "proto":"<base64 std of proto.Marshal(WebMessageInfo)>"}
```

- Omit empty strings inside `key`. `proto` is omitted for tombstones: a deleted message stores `{"v":1,"key":{…}}` (TS stored `{key}`); a cleared chat stores `{}` (TS did the same).
- Binary protobuf, not protojson: stable across proto field renames, smaller, and exact for bytes fields (media keys, thumbnails). It also keeps text that PostgreSQL refuses (§14.2), because base64 can hold every byte.
- `normalize.EncodeRaw(env) (json.RawMessage, error)` and `normalize.DecodeRaw(raw json.RawMessage) (*Envelope, error)`; a missing `proto` decodes to an envelope with `Info.Message == nil`.
- On edit (§14.2), replace `Info.Message` with the edited content and keep the rest of the stored `WebMessageInfo`.

**Uses of `raw_content`:**

1. `GetMessageForRetry(requester, to, id)`: look the message up by `(session, WA id, chat jid = to)` through `sink.FindRawMessage` (TS `findLegacyMessage`, which throws `AMBIGUOUS_MESSAGE_ID` on duplicates; return nil then) and return `Info.Message`. Bound it with a 5 s context; log warn `Error retrieving message from the database` and return nil on errors.
2. Quoting a reply (§15.4): `ContextInfo{StanzaID, Participant, QuotedMessage}` from the stored envelope.
3. Edit and delete-for-everyone: the key (§15.6).
4. Media download: the media sub-message (§12.13, §16).

### 12.9 Event dispatch table

`rt.handle(gen, evt) bool` is the only handler registered on a client. It returns `true` unless a transient infrastructure error occurred (database unavailable, context deadline): then it logs the error and returns `false`, so whatsmeow does not ack the message and replays it from the decrypted-event buffer after reconnecting. It first drops the event (returning `true`) when `gen` is stale, the runtime is marked for deletion, or a logout is running (TS `markedForDeletion || logoutTask || client !== this.client`). A history notification is not stale while its login lasts, and while a logout is running it returns `false`: an archive can give up and keep the login (§12.10). Each case runs inside `rt.pending.Add/Done`. Panics are recovered, logged as `WhatsApp event processing failed` with the event type, and return `true` (a poison event must not stall the session forever).

Webhook event names and payload shapes are defined in §17.6. "Forward" means `forwarder.Forward(sessionID, event, payload)`, which never blocks (§17.3).

| whatsmeow event | Persistence (chat store, §14.2) | Forwarded event(s) | Notes |
|---|---|---|---|
| `*events.Message` | see the message pipeline below | `inbound-message.upsert` or `outbound-message.upsert`, plus derived events | |
| `*events.UndecryptableMessage` | none | none | log warn with the message ID, because production drops whatsmeow's own warnings. No log for chats that step 1 of the pipeline skips, for status messages, and for what WhatsApp keeps from linked devices (`view_once`, `sender_drop`). whatsmeow already re-requests the message from the phone (`AutomaticMessageRerequestFromPhone`); Baileys inserted a placeholder row, Go does not (§29). |
| `*events.Receipt` | for each id in `MessageIDs`: `UpdateMessage(status)` (keeps the max status) | DM: `messages.update`; group or broadcast with a participant: `message-receipt.update` | Mapping below. |
| `*events.ChatPresence`, `*events.Presence` | none | `presence.update` | §12.11 (also realtime typing). |
| `*events.Message` from our own account with a `HistorySyncNotification` | stored in `wa_history_batches` first; then the message pipeline, which skips it | `messaging-history.set` (counts summary), when the batch is downloaded | §12.10. `false` when it could not be stored. whatsmeow sends no `*events.HistorySync` with `ManualHistorySyncDownload`. |
| `*events.Contact` (app-state contact) | `StoreContacts([{id: evt.JID, name: Action.FullName, lid: Action.LidJID, phoneNumber: Action.PnJID}])` | `contacts.upsert` `[{id, lid, phoneNumber, name}]` | |
| `*events.PushName` | `StoreContacts([{id: evt.JID, notify: evt.NewPushName}])` | `contacts.update` `[{id, notify}]` | |
| `*events.Picture` | `StoreContacts([{id: evt.JID, imgUrl: "removed"}])` when `evt.Remove`; nothing for "changed" (TS ignored `changed`) | `contacts.update` `[{id, imgUrl:"changed"\|"removed"}]` | Group pictures forward the same shape with the group id. |
| `*events.JoinedGroup` | none | `groups.upsert` `[GroupDTO]` | GroupDTO §12.15. |
| `*events.GroupInfo` | none | `groups.update` `[{id, author, …changed fields}]`; one `group-participants.update` per non-empty `Join`/`Leave`/`Promote`/`Demote` list | |
| `*events.Blocklist` | none | `Action == BlocklistActionDefault` (full list): `blocklist.set` `{blocklist:[jids]}`; otherwise `blocklist.update` `{blocklist:[jids], type:"add"\|"remove"}` per change kind | |
| `*events.CallOffer`, `*events.CallOfferNotice`, `*events.CallAccept`, `*events.CallReject`, `*events.CallTerminate` | none | `call` `[CallDTO]` | §12.12. |
| `*events.LabelEdit` | none | `labels.edit` `{id, name, color, deleted, predefinedId}` | WhatsApp Business labels; never persisted (TS did not persist them either). |
| `*events.LabelAssociationChat` | none | `labels.association` `{association:{type:"chat", chatId, labelId}, type:"add"\|"remove"}` | |
| `*events.DeleteChat` | none | `chats.delete` `[jid]` | |
| `*events.ClearChat` | `DeleteChatMessages(jid)` | `messages.delete` `{jid, all:true}` | |
| `*events.DeleteForMe` | `UpdateMessage(key, deleted)` | `messages.delete` `{keys:[{remoteJid, fromMe, id, participant}]}` | |
| `*events.Archive`, `*events.Mute`, `*events.Pin`, `*events.MarkChatAsRead` | `StoreChatSummaries([{id: evt.JID}])` | `chats.update` `[{id, archived?, muteEndTime?, pinned?, unreadCount?}]` | `storeChatSummaries` only uses `id` and `name` (TS). |
| `*events.MediaRetry` | none | `messages.media-update` `[{key, media:{directPath}\|null, error:{code, message}\|null}]` (decrypt with the stored media key when the message is known; unknown message → `media: null, error: {code: 404, message: "Message not found"}`) | Also delivered to the waiting download (§12.13). |
| connection events | §12.7 | `connection.update` | |
| everything else | none | none | log debug with the Go type name. |

**Message pipeline** (`*events.Message`, TS `onMessagesUpsert` + `saveMessage` + Baileys `processMessage`):

1. Skip (return `true`, nothing forwarded): newsletter chats (`Info.Chat.Server == types.NewsletterServer`); group chats when `cfg.IgnoreGroups` (TS `shouldIgnoreJid`); peer messages from our own devices (`Info.Category == "peer"`: app-state keys and history-sync notifications, internal sync traffic; §29); an event with only a sender key (`normalize.OnlySenderKey`). A group message can have two encrypted parts, one with the sender's key for the group and one with the content. The first message of a device always does, and some apps, such as whatsmeow, send the key each time. whatsmeow sends an event for each, both with the ID of the message, while Baileys joins them. Stored, the first one would be an `unknown` message, and the content would then count as already stored ([#105](https://github.com/benalexb/zappaz-go/issues/105)). Also an answer of the phone to a request for a missing message (`UnavailableRequestID`) that has no content, because the sender can still send the message again.
2. Build the envelope (§12.8). If our own JID's LID mapping is needed, `cli.Store.LIDs.GetPNForLID` resolves `RemoteJIDAlt` for LID chats that came without an alt (TS `resolveMessagePhone`). Lookup errors are logged and ignored.
3. **Poll votes** (`pollUpdateMessage`): `vote, err := cli.DecryptPollVote(ctx, evt)`. On success: `UpdateMessage(target key = pollUpdateMessage.pollCreationMessageKey, {pollUpdates: [PollUpdate{key: this message's key, vote, senderTimestampMs}]})` and forward `messages.update` with `pollVotes`. **No row is stored for the vote envelope** (TS stored an `unknown` row; Baileys rc14 had live vote decryption disabled; §29). On decrypt failure: log debug and continue as a normal message. A client without `DecryptPollVote` is logged once per runtime at error, then the vote continues as a normal message.
4. `ref, err := sink.StoreMessage(ctx, id, env, live, ownJID, "")`. Identity conflicts (`CONTACT_IDENTITY_CONFLICT`, raised by the normalizer or the store) are logged as `WhatsApp batch processed with identity conflicts` (warn) and the message is **not forwarded** (TS `continue`); they are not handler failures. Transient errors return `false`. Any other error is logged, and the message is acknowledged but neither stored nor forwarded. Characters that PostgreSQL refuses are no reason for that, except in an identifier (§14.2).
5. Forward exactly one `inbound-message.upsert` (`!FromMe`) or `outbound-message.upsert` (`FromMe`) with `{message: webhookMessage(normalizeWithThumbnails(env), ref)}` (§13.12). This includes status broadcasts and protocol envelopes, which store nothing (`ref == nil` → `id`/`conversationId` null), exactly like TS.
6. Derived events, after the upsert:
   - reaction (`reactionMessage` with a key id): the store already applied it in step 4; forward `messages.reaction` `{reactions:[…]}` (§13.11).
   - `protocolMessage` type `REVOKE` (0) or `MESSAGE_EDIT` (14): the store already applied it; forward `messages.update` `{messages:[reference of the target key]}`.
   - poll vote: step 3.
7. Calls with `messageOnCall` and send history are handled in §12.12 and §15.

**Receipt mapping** (`*events.Receipt`):

| `evt.Type` | Status | Timestamp field |
|---|---|---|
| `ReceiptTypeDelivered` (`""`) | 3 `DELIVERY_ACK` | `deliveredAt` |
| `ReceiptTypeRead`, `ReceiptTypeReadSelf` | 4 `READ` | `readAt` |
| `ReceiptTypePlayed` | 5 `PLAYED` | `playedAt` |
| anything else (`played-self`, `sender`, `retry`, `server-error`, `inactive`, `peer_msg`, `hist_sync`) | ignore | — |

The receipt's message key is `{remoteJid: evt.Chat, id, fromMe: !evt.IsFromMe, participant: evt.Sender (groups)}`: a receipt from someone else concerns our message; a `*-self` receipt from our other device concerns their message. DMs forward `messages.update` `{messages:[{…reference, status}]}`. Groups and broadcast lists forward `message-receipt.update` `{receipts:[{…reference, recipientId: evt.Sender, deliveredAt, readAt, playedAt}]}` (only one timestamp is non-null per event). Both also call `UpdateMessage` with the status.

### 12.10 History sync

Reference: TS `onMessagingHistorySet`, `ChatHistorySync`, `enrichContactPhones`.

- **Persist only when `cfg.SyncFullHistory` is true.** TS used Baileys `shouldSyncHistoryMessage: () => syncFullHistory`, which skipped every history notification (contacts, chats and messages) when false. When the flag is off, the engine still downloads each batch, because `DownloadHistorySync` makes whatsmeow store push names, LID mappings, message secrets and account settings in its own tables, which the engine needs. It ignores the content: no import, no progress, no event, and a failure is only logged. Forward `messaging-history.set` once per batch, only when the flag is on (TS forwarded it whenever Baileys emitted it, which only happened with the flag on). A restart between the event and the end of the batch can repeat it.
- **Forwarded payload** (counts summary instead of raw arrays, §29): `{syncType:"INITIAL_BOOTSTRAP"|"FULL"|"RECENT"|"PUSH_NAME"|"NON_BLOCKING_DATA"|"ON_DEMAND"|…, progress:<int|null>, chunkOrder:<int|null>, conversations:<n>, contacts:<n>, messages:<n>}`.
- **Queue:** WhatsApp announces each batch with a `HistorySyncNotification` and does not announce it again once it is acknowledged. whatsmeow's own download keeps the notifications in memory, uses the connection's context, does not try a failed download again and reports none, so a new client or a restart lost batches ([#76](https://github.com/benalexb/zappaz-go/issues/76)). The engine sets `ManualHistorySyncDownload` and does it itself:
  - The handler stores the notification in `wa_history_batches` before it returns `true`. whatsmeow sends its `hist_sync` and `peer_msg` receipts before the handler runs, and for Baileys `peer_msg` is the whole acknowledgement of such a message. So WhatsApp may not send a notification again that could not be stored. The write therefore goes on for up to 5 seconds, also while the server stops, and a transient failure (§12.9) is tried again in that time. After that the handler returns `false`.
  - One worker goroutine per login and queue takes the batches in the order in which they came: download, import, mark the row as done (`notification = NULL`), then `cli.DeleteMedia`, as whatsmeow does after its own download. The row stays, so a notification that WhatsApp delivers twice is imported once.
  - `DownloadHistorySync` runs with `synchronousStorage`. In the background, whatsmeow could write to the device's tables after a logout deleted the device.
  - A batch is `complete` when `syncType == FULL && progress == 100`.
- whatsmeow only logs an error when it stores its own part of a batch. For a passing one, such as a connection that is cut, `DownloadHistorySync` of the engine's client returns it with the batch, and the batch is tried again. The writes report it through the context (`noteLostWrite`, `wa/devicestore.go`). The last attempt logs it and imports the batch without whatsmeow's part. Any other error costs only what whatsmeow could not store.
- **Failures:** a batch gets 8 attempts, with 5 s after the first one, then twice as long each time, up to 5 minutes: about 10 minutes of waiting in all. The batches behind it wait, so the order stays. An attempt is counted in the row before it starts, so a batch that crashes the process does not do it for ever. A download has 10 minutes, so a media server that hangs can hold the batches up for about 90 minutes.
  - Tried again: every failed download that is not in the next line, a passing error when whatsmeow stores its part, and an import that failed for a transient reason (`transient`, §12.9). An import that starts over is harmless, because the chat store ignores a history message that it has. Only the progress counts the messages again.
  - Final at once: HTTP 4xx except 408 and 429, a wrong hash or key, content that is not zlib or not a `HistorySync`, a path that `validDirectPath` refuses (§16.5), and a panic.
  - A contact, chat or message that is refused for good, or a final error of the phone lookup, costs only that item: the rest of the batch is imported. The batch is then over like any other (marked as done, `complete`, deleted from the media server), but it is logged once with the number of such items and the first error, and it sets `markFailed`. When a transient failure follows, the whole batch is tried again and reports its refused items at the end.
  - A batch that failed for good is logged as `history sync batch failed`, sets `markFailed` and is marked as done. The next one goes on.
  - The worker waits while the session is not `open`, without using up an attempt, and then takes the current client. It never connects one. An error of the queue's own queries waits 5 s and has no limit.
- **Lifetime of the queue:** the queue belongs to the login (`device_jid`), not to the connection. Its context comes from the engine.
  - The dial of a paired session, the first connection after a pairing, or the first notification starts the workers. So batches that a restart left are imported as soon as the session is open, with a progress that counts from zero.
  - A reconnect of the same login, by whatsmeow or by a connect that opens a new client, changes nothing: the running download or import, the waiting batches and the progress stay. A notification that the replaced client still delivers counts too.
  - The login ends where the runtime gives up `device_jid`: logout (local, remote, and the one in disable, archive and delete, even if the archive then fails), 402/403/406 (§12.7), and a connect that finds the stored device gone. That cancels a download, an import and a wait at once and discards the progress. The write that changes `device_jid` in the row deletes the batches of the old login in the same statement, and so does `ClearSessionMessages` (§14.10). The next login starts from zero.
  - The workers count in `rt.pending`. A logout and a delete therefore clear the data only after it has ended.
  - `Engine.Stop` cancels it too and waits only until it has ended. The batch that was cut off and the ones behind it stay in the table for the next start.
- **Batch processing order** (copy TS):
  1. Collect explicit LID↔PN pairs: `GetPhoneNumberToLidMappings()` (`GetPnJID`, `GetLidJID`), each conversation's `GetPnJID()`/`GetLidJID()` with its id, and every message key's `[remoteJid, alt]`. A pair that contradicts an earlier pair in the same batch is logged as `Invalid history identity mapping` and skipped.
  2. `StoreContacts`, one contact per call: for every conversation with a private JID, `{id, name: displayName or name or username, lid, phoneNumber}`; for every pushname `{id, notify}`; plus `{id: lid, phoneNumber: pn}` for every pair. The phone lookup tries the batch pairs first, then `cli.Store.LIDs.GetPNForLID`. Advance `contacts` by `processed`; conflicts mark the sync failed.
  3. `StoreChatSummaries([{id, name}])` for every conversation, one per call. Advance `conversations`.
  4. Messages: for each conversation, each `HistorySyncMsg.GetMessage()` → envelope → `StoreMessage(source "history")`. Advance `messages` by 1 per message; an identity conflict marks the sync failed and continues.
  5. If pairs were collected: `EnrichContactPhones(lookup, lids)`.
- **Progress state** (port `ChatHistorySync` exactly, with a mutex): `progress = {phase: saving|waiting|complete|error, messages, contacts, conversations, errorId?}`, `status = error` when failed, `syncing` when progress exists and phase ≠ complete, else `idle`. Publish `ChatChange{State}` when a notification is stored, before and after each batch, on failure and on acknowledgement; for message advances only every 50 messages. `markFailed` sets a fresh `errorId` (UUID v4). `AcknowledgeHistorySyncError(errorID)` clears the failure when the id matches.
- **Completion** (first time all stored batches are done, `complete` was seen and nothing failed): run `EnrichContactPhones(lookup = cli.Store.LIDs.GetPNForLID, lids = nil)` once (TS post-sync enrichment); errors are logged as `Post-sync contact enrichment failed`.
- **Older messages on request** (`OlderMessages`, §29.7): `POST …/messages/older` takes the oldest stored message of the conversation and sends `BuildHistorySyncRequest` for the 50 messages before it as a peer message, with a message ID that is generated first. The phone answers with a notification of type `ON_DEMAND`, which goes through a queue of its own (`wa_history_batches.on_demand`), so it does not wait for the import after a login.
  - Such a batch is imported and forwarded also while `SyncFullHistory` is off. It never changes the progress, and a failure is only logged. It stays in the queue over a restart.
  - A private chat is named by its phone number, and by its LID after 10 s without an answer or after an answer without messages. A phone number that only whatsmeow knows is first stored on the contact (`EnrichContactPhones`). A group is named by its JID.
  - The request waits up to 30 s. A batch answers it when `peerDataRequestSessionId` is the ID of the request, or when it has no ID and the same chat. Without an answer: 504 `PHONE_NOT_RESPONDING`. A logout, a shutdown or a lost connection: 409. A batch that comes later is imported all the same. Callers that ask for the same messages share the request.
  - The oldest message that is not deleted is the one to start from. When an answer brings nothing that is stored, the next request starts from the oldest message in that answer. This goes on for up to 30 s and 10 requests in one call, and over calls until the login ends. It ends at the time when the chat was last deleted, because older messages are not stored again.
  - Such a batch gets 2 attempts and 20 s for each download, because others wait behind it and it can be asked for again.
  - `imported` is the number of new messages up to the time of the old first one. `hasMore` is false when `endOfHistoryTransferType` says that nothing more remains or that there is no access to it, and when the answer has no message before the one that was asked for.
- **Resurrection protection** lives in the chat store: history messages for a conversation with a deletion receipt are dropped unless newer than `history_before` (§14.4).

### 12.11 Presence and typing

- `*events.ChatPresence` → forward `presence.update` `{id: Chat, presences: {<Sender>: {lastKnownPresence: "composing"|"recording"|"paused"}}}` (`recording` = composing with `Media == types.ChatPresenceMediaAudio`). Then TS `publishReceivedTyping`: for a **private** chat, if the sender is not one of our own JIDs and the state is composing (not recording), find the non-group conversation with at least one message matching the JID identity (§14.1) and publish `ChatChange{Typing: {ConversationID}}`.
- `*events.Presence` → forward `presence.update` `{id: From, presences: {<From>: {lastKnownPresence: "available"|"unavailable", lastSeen: <unix seconds, only when known>}}}`.
- `SubscribeConversationPresence(ctx, sessionID, conversationID)` (TS `subscribeConversationPresence`): runtime must exist, be enabled and `open`; the conversation must exist and not be a group; then `cli.SubscribePresence(ctx, jid)`; returns `true`. Any failed precondition returns `false`, not an error.
- Typing indicators for sends (`delay`) are in §15.5.

### 12.12 Calls

whatsmeow splits Baileys' single `call` event into typed events. Map each to Baileys' `WACallEvent` shape:

| Field | Value |
|---|---|
| `id` | `CallID` |
| `from` | `CallCreator` (fallback `From`), non-AD |
| `chatId` | `From`, non-AD |
| `groupJid` | `GroupJID` or `null` |
| `isGroup` | `GroupJID` set, or `CallOfferNotice.Type == "group"` |
| `isVideo` | offer: `evt.Data.GetOptionalChildByTag("video")` found; notice: `Media == "video"`; later events: copied from the cached offer |
| `status` | `CallOffer`/`CallOfferNotice` → `offer`; `CallAccept` → `accept`; `CallReject` → `reject`; `CallTerminate` → `timeout` when `Reason == "timeout"`, else `terminate` |
| `date` | `Timestamp` as ISO-8601 |
| `offline` | `false` (whatsmeow does not expose the stanza's `offline` attribute; §29) |

- Cache offers by call id (`isVideo`, `isGroup`) for 10 minutes in a small map swept on access (Baileys `callOfferCache`).
- On `offer` (TS `onCall`, first call of the event only): if `cfg.RejectCalls`, `cli.RejectCall(ctx, CallCreator, CallID)`; if `cfg.MessageOnCall` is non-empty (independent of `rejectCalls`, like TS), send it as a text message to the caller through the normal send path (§15) with `delay: 1000` (typing indicator), which also records send history and forwards `messages.send`. Run the send in a tracked goroutine so the event handler returns immediately.
- Forward `call` `[CallDTO]` for every call event.

### 12.13 Media download and retry

Reference: TS `lib/whatsapp-media-download.ts`, Baileys `downloadMediaMessage` + `reuploadRequest`. Used by §16 when media is not persisted yet.

1. Decode the stored envelope; take the downloadable sub-message after normalization (§13.3) and interactive unwrapping (§13.7): image, video, audio, document or sticker. None → 404 `MEDIA_UNAVAILABLE` "Media is no longer available".
2. If `FileLength` is set and larger than `MediaMaxFileSizeBytes` → 413 `PAYLOAD_TOO_LARGE` "Media exceeds N MiB" (TS message) without downloading.
3. `cli.DownloadToFile(ctx, msg, file)` into a temp file under `os.TempDir()` (removed on every path). whatsmeow verifies the SHA-256 and decrypts; it only talks to WhatsApp media hosts. Enforce the size limit while writing (wrap the file in a writer that fails past the limit).
4. If the error is `whatsmeow.ErrMediaDownloadFailedWith403`, `…404` or `…410` (expired on the CDN), or the message has a media key and no direct path: request a re-upload once:
   - Register a waiter for `(messageID)` on the runtime, then `cli.SendMediaRetryReceipt(ctx, &types.MessageInfo{…from the key…}, mediaKey)`.
   - Wait up to 30 s for `*events.MediaRetry` with that id. `whatsmeow.DecryptMediaRetryNotification(evt, mediaKey)`; result must be `MediaRetryNotification_SUCCESS` with a direct path, else 404 `MEDIA_UNAVAILABLE`.
   - Set the new `DirectPath` on the sub-message, **persist it** into `raw_content` (re-encode the envelope; a short transaction under the session lock, §7.4), and retry the download once.
5. Return the temp file path, size and MIME type (`Mimetype` field, else sniffed, §16.3).

### 12.14 JID handling (`internal/wa/jidutil`)

Pure functions with table tests, no whatsmeow client:

- `NormalizedUser(s string) string`: port Baileys `jidNormalizedUser` exactly: no `@` → `""`; take the part before `@`, cut at `:` (device) and then at `_` (agent); server `c.us` becomes `s.whatsapp.net`; return `user@server`.
- `PrivateIdentifier(s) string`: `NormalizedUser(s)` if it matches `^\d+@(s\.whatsapp\.net|lid)$`, else `""`.
- `ContactIdentifiers(jids ...string) (phone, lid string, err error)`: port `contactIdentifiers`, including the `CONTACT_IDENTITY_CONFLICT` error (409, "Conflicting WhatsApp contact identifiers; existing history was preserved") when two different phones or two different LIDs appear.
- `MessageContactIdentifiers(key normalize.Key) ([]string, error)`: primary = `PrivateIdentifier(RemoteJID)`; none → empty; if `AddressingMode` is set and disagrees with the primary's kind (`lid` vs `pn`) → conflict; returns `[primary, PrivateIdentifier(RemoteJIDAlt)]`.
- `IsStatusBroadcast(jid)` (`status@broadcast`), `IsGroup` (`@g.us`), `IsNewsletter` (`@newsletter`), `IsPrivate` (`@s.whatsapp.net` or `@lid`, TS `privateJid`).
- **`CreateJID(input string) string`**: port TS `JidCreator.createJid` exactly (summary of its rules: a value already containing `@` is returned as is; otherwise remove spaces, `+`, `(` and `)`, cut at `:`; a value containing `-` with length ≥ 24, or only digits with length ≥ 18, becomes `<value>@g.us`; Mexican (`52`) and Argentinian (`54`) numbers drop the third digit when TS does; Brazilian (`55`) numbers drop the 9th digit when the joker digit is ≥ 7 and the DDD is ≥ 31; the result is `<digits>@s.whatsapp.net`). Unlike TS, an identifier with `@bot` is returned as is (§29.7, entry 79). Copy every case from `test/**/jid-creator*.test.ts` into a Go table test.
- **`OtherForm(digits string) string`** (not in TS): the other form of a phone number that `CreateJID` shortens, in both directions: `52 1` + 10 digits ↔ `52` + 10, `54 9` + 10 ↔ `54` + 10, and `55` + DDD + `9` + 8 digits ↔ without the `9` where `CreateJID` drops it. Empty for any other number.

### 12.15 WhatsApp actions

All actions go through `Engine.Conn(sessionID)`, which returns 409 `SESSION_NOT_ENABLED` "Session is disabled" or 409 `SESSION_NOT_CONNECTED` "Session is disconnected" instead of TS's `200 null` (§29). REST routes that already run `RequireConnectedSession` keep returning that guard's 400 first (§9.6). Response bodies match TS controllers exactly:

| Action (route in §19) | whatsmeow | Response body |
|---|---|---|
| update profile name | `cli.SendAppState(ctx, appstate.BuildSettingPushName(name))` | `{status:"success", message:"Profile name updated", name}` |
| update profile status (About) | `cli.SetStatusMessage(ctx, types.SetStatusInput{Text: &status})` | `{status:"success", message:"Profile status (about) updated", profileStatus}` |
| update display picture (own or group) | own: `cli.SetGroupPhoto(ctx, types.EmptyJID, jpeg)` (no target attribute, like Baileys); group: `cli.SetGroupPhoto(ctx, groupJID, jpeg)`. Source image via §18 (URL or base64), converted to a 640×640 JPEG (centre cover crop like sharp's default `resize(640, 640)`, quality 50 like Baileys `generateProfilePicture`) under the media semaphore (§16.8). A 401 from WhatsApp → 400 `BAD_REQUEST` "Access denied to update display picture. If you are updating a group, make sure you are an admin and the group exists." (TS mapped `AccessDeniedError` to `BadRequestError`). Any other error propagates (500, or the mapped AppError); TS logged and swallowed it and still answered success (§29). Every identifier input goes through `jidutil.CreateJID` first (TS `JidCreator.createJid`) | `{status:"success", message:"Display picture updated"}` |
| get display picture | `cli.GetProfilePictureInfo(ctx, jid, &whatsmeow.GetProfilePictureParams{Preview:false})`; `nil` or `ErrProfilePictureNotSet`/`ErrProfilePictureUnauthorized` → 404 "Display picture not found"; download the URL through the SSRF client and return base64 | `{url, base64}` |
| is on WhatsApp | phone JIDs only (else 400 "Invalid JID"); `cli.IsOnWhatsApp` with `"+" + user` and its other form (§12.14); true when one of them has an account | `{isOnWhatsApp: bool}` |
| get about | `cli.GetUserInfo(ctx, []types.JID{jid})`; missing → 404 "Unable to determine status of contact: <jid>" | `[{id, status:{status, setAt:null}}]` (§29) |
| block / unblock | `cli.UpdateBlocklist(ctx, jid, events.BlocklistChangeActionBlock\|Unblock, "")` | `{status:"success", message:"Contact <jid> blocked\|unblocked"}`; a phone number without WhatsApp → 400 `RECIPIENT_NOT_ON_WHATSAPP` (§15.1) |
| get privacy | `cli.TryFetchPrivacySettings(ctx, true)` | flat map keyed by WhatsApp category names: `last`, `online`, `profile`, `status`, `groupadd`, `readreceipts`, `calladd`, `messages`, `defense`, `stickers` (Baileys `reduceBinaryNodeToDictionary`; omit unknown) |
| update one privacy setting | `cli.SetPrivacySetting(ctx, types.PrivacySettingType…, value)` | `{status:"success", message:"<X> privacy updated", privacy}` with TS's `<X>` texts (`Last seen`, `Online`, `Profile picture`, `Status`, `Read receipts`, `Groups add`) |
| default disappearing mode | `cli.SetDefaultDisappearingTimer(ctx, d)` with `ONE_DAY` 86400 s, `ONE_WEEK` 604800 s, `THREE_MONTHS` 7776000 s, `OFF` 0 | `{status:"success", message:"Default disappearing mode updated", mode}` |
| list groups | `cli.GetJoinedGroups(ctx)` | `[GroupDTO]` |
| create group | `cli.CreateGroup(ctx, whatsmeow.ReqCreateGroup{Name, Participants})`, then `SetGroupDescription` when given; errors → 400 "Failed to create group" | `GroupDTO` |
| update group | sequential, only the provided fields, in this order: `SetGroupName`, `SetGroupDescription`, `SetGroupAnnounce`, `SetGroupLocked` | `{status:"success", message:"Group updated"}` |
| invite code | `cli.GetGroupInviteLink(ctx, jid, false)`; error → 400 "Failed to retrieve group invite code" | `{status:"success", inviteCode, inviteUrl:"https://chat.whatsapp.com/<code>"}` |
| revoke invite | `cli.GetGroupInviteLink(ctx, jid, true)` | `{status:"success", message:"Invite code revoked", newInviteCode, newInviteCodeUrl}` |
| leave group | `cli.LeaveGroup(ctx, jid)` | `{status:"success", message:"Left group"}` |
| participants add/remove/promote/demote | `cli.UpdateGroupParticipants(ctx, jid, jids, whatsmeow.ParticipantChangeAdd\|Remove\|Promote\|Demote)` returns `[]types.GroupParticipant` | array of `{status, jid}` per participant (TS passed Baileys' result through): `status` is `"200"` when `Error == 0`, otherwise `strconv.Itoa(Error)` (for example `"403"`, `"409"`) |
| send group invite | text "Join my group with this invite link 👇\n<link>" (or the given message) sent with link preview through §15 | `{status:"success", message:<send result>}`; error → 400 "Failed to send group invite", but a phone number without WhatsApp → 400 `RECIPIENT_NOT_ON_WHATSAPP` (§15.1) |
| refresh own profile picture (`refreshProfilePicture`, also hourly §22) | `GetProfilePictureInfo(own jid)`; not set → `null` | conditional update of `profile_picture_url` (only when different and session still open/enabled/not archived), publish sessions invalidation on change |

**GroupDTO** (Baileys `GroupMetadata` field names, mapped from `types.GroupInfo`):

| JSON | Source | JSON | Source |
|---|---|---|---|
| `id` | `JID` | `desc` | `Topic` (or `null`) |
| `addressingMode` | `AddressingMode` (`"pn"`/`"lid"`) | `descId` | `TopicID` |
| `owner` / `ownerPn` | `OwnerJID` / `OwnerPN` | `descOwner` / `descOwnerPn` | `TopicSetBy` / `TopicSetByPN` |
| `subject` | `Name` | `descTime` | `TopicSetAt` (unix seconds) |
| `subjectOwner` / `subjectOwnerPn` | `NameSetBy` / `NameSetByPN` | `linkedParent` | `LinkedParentJID` |
| `subjectTime` | `NameSetAt` (unix seconds) | `restrict` | `IsLocked` |
| `size` | `ParticipantCount` (or `len(Participants)`) | `announce` | `IsAnnounce` |
| `creation` | `GroupCreated` (unix seconds) | `isCommunity` | `IsParent` |
| `isCommunityAnnounce` | `IsDefaultSubGroup` | `joinApprovalMode` | `IsJoinApprovalRequired` |
| `memberAddMode` | `MemberAddMode == "all_member_add"` | `ephemeralDuration` | `DisappearingTimer` when `IsEphemeral`, else omitted |
| `participants` | `[{id: JID, phoneNumber: PhoneNumber, lid: LID, admin: "superadmin"\|"admin"\|null}]` | | |

Empty JIDs and zero times are `null`. MCP's `list_groups` strips `participants` (§20).

### 12.16 Concurrency, ordering and shutdown

- whatsmeow calls handlers sequentially per client, in arrival order. Do not spawn goroutines for persistence: ordering (edit after create, receipt after send) depends on it. Only fire-and-forget side work (profile picture refresh, message-on-call, QR loop) runs in goroutines, always tracked by `rt.pending` and bound to the runtime context.
- Handlers never wait on webhooks or realtime: both are queued (§11.6, §17.3).
- The chat store serializes writes per session with the advisory lock (§7.4), so API sends and live events for the same session cannot interleave inside a transaction.
- **One server for each database** (`db.InstanceLock`). A deployment can start the new server before it stops the old one, as Docker Swarm does with `start-first`, the default of a Dokploy application. WhatsApp keeps one connection for each device, so the new server took the sessions, the old one got a 440 for each and stored `close` over the `open` of the new one, and the list showed connected sessions as disconnected. Now a server calls `engine.Start` only while it holds the advisory lock `zappaz:whatsapp` (§7.4), and releases it after `engine.Stop`.
  - When the lock is taken, the new server listens and is healthy, because the platform stops the old one only then. It tries again every 500 ms, logs that it waits (once a minute), and then loads the global webhooks again and runs `Start`. An error there stops the process, as usual, although the old server is gone by then. When the new server is stopped first, the old one has lost nothing.
  - Until then the engine has no sessions. Actions answer that the session is not connected or not enabled. The session list shows the rows, which the old server keeps up to date. Create, update, connect, logout, archive and delete wait up to 30 s (`svc.WaitFor`), because only the old server could apply them, and then answer 503 `SERVER_STARTING`.
  - The lock belongs to a session of the database, so it also ends when the process is killed. When its connection breaks, for example because the database restarts, the server takes it again and keeps its sessions meanwhile. If another server that waited was faster (`Lost`), it disconnects its sessions and exits with an error. The platform starts it again, and it waits. The database can count a broken connection as the holder until it notices the break, so the server compares the holder with the process ids of its own connections.
- **Startup** (`Engine.Start`): orphan device cleanup (§12.4); load `wa_sessions` where `archived = false` with their config (TS `loadStoredSessions`); set the status of the enabled ones to `connecting`, because a row can still say `open` from before the restart; create runtimes and load webhooks only for enabled sessions; log `Loaded N whatsapp session(s)` and return. An error up to here stops the process, except for the webhooks of one session, which is only logged. The sessions then connect in the background, with at most 4 connects in flight. Every network step of a connect has a time limit (20 s until the websocket is open, §12.5, then whatsmeow's 20 s for the noise handshake), so neither a server nor a proxy that does not answer can stop the queue.
  - A session that waits for its turn is known, enabled and `connecting`. Actions that need a connection answer `SESSION_NOT_CONNECTED`.
  - A connect on a waiting session starts at once and is not counted in the 4. A logout, disable, archive or delete does its usual cleanup. The turn then does nothing.
  - A turn that fails comes again after a pause, not counted in the 4 (§12.7).
  - When `serving` ends (the shutdown signal), no other turn starts, and that pause ends without a dial.
- **Shutdown** (`Engine.Stop`, §8.12): mark the engine stopping (the reconnect hook returns false), end the context of every connection, `cli.Disconnect()` every client (never `Logout`), wait up to 10 s for the running connects and for every runtime's `pending`, then return. An event that arrives while `Stop` waits for `pending` is reported to whatsmeow as not processed, so it is not acknowledged. whatsmeow also decrypts and acknowledges with the connection's context, so from the start of the shutdown nothing is acknowledged. A message that was being handled is sent again after the restart. If it was decrypted, its text is in whatsmeow's event buffer, and storing it twice changes nothing. A history import is cut off and goes on after the restart (§12.10). A `Disconnected` event that the shutdown itself causes is ignored. A connect that ends after `Stop` looked for clients closes its own.

### 12.17 Tests

- `jidutil`: table tests for `NormalizedUser`, `ContactIdentifiers` (conflicts), `MessageContactIdentifiers`, `CreateJID` (all TS cases).
- Envelope building from fixture `events.Message` values (DM inbound/outbound with alts, group with participant alt, DSM-wrapped, history `WebMessageInfo`) and `EncodeRaw`/`DecodeRaw` round trips.
- Failed dials: the repeats, their limit and pauses, what ends the pause (each action, the shutdown signal, `Stop`), and the events that must not be repeated.
- Lifecycle: drive `rt.handle` with synthetic events against a fake `SessionStore`, `MessageSink` and `Forwarder`: Connected, Disconnected, LoggedOut (401 vs 403), TemporaryBan, StreamReplaced; assert persisted fields, forwarded payloads and that stale generations are ignored.
- QR: the 7th code and the timeout both close the session and clear the QR; PNG geometry.
- Receipts: type → status table; DM vs group routing.
- Calls: shape mapping, offer cache, reject and message-on-call triggers.
- History: batch ordering, progress transitions, acknowledgement, completion runs enrichment once. The lifetime of the queue: each way a login ends and is followed by a new one, a logout, delete or stop during a batch, and a reconnect of the same login.
- History downloads, with a real whatsmeow client and a fake media server: a new client and a restart in the middle of an import lose no batch, passing and final failures, the limit of attempts, each end of a login during a download and during a wait, and full sync turned off.
- A build-tagged integration test (`//go:build whatsapp`) that pairs a real phone, sends and receives a message and logs out. It is run manually before releases, never in CI (§26).
---

## 13. Message normalization

Reference: `lib/whatsapp-event-normalizer.ts`, `lib/whatsapp-interactive.ts`, `lib/whatsapp-poll.ts`, `lib/vcard.ts`, `lib/chat-thumbnail.ts`, `lib/chat-link-preview.ts`, `lib/webhook-message.ts`, `shared/whatsapp-format.ts` (`hasWhatsAppLink`), Baileys `normalizeMessageContent`, and the documented payloads in `modules/docs/webhook-payloads.ts`.

`internal/wa/normalize` turns an `Envelope` (§12.8) into the **public normalized message**: the `payload.message` of message webhooks and the basis of the `content` stored in `wa_messages` (§13.12), from which the REST/realtime DTOs are built (§14.5). It is pure: no DB, no network, no clock (callers pass what they need). It is the most behaviour-dense code in the app, so port it **function by function** from the TS files above and test it with golden fixtures (§13.13).

### 13.1 Porting rules for protobuf values

TS reads Baileys' protobufjs objects; Go reads generated proto2 structs. Apply these rules mechanically:

| TS | Go |
|---|---|
| `a ?? b` on a proto field | `a` when the field is **present**, else `b`. Present means: a non-nil pointer for optional scalars and messages; for `oneof` members, the oneof holds that member (type switch on the wrapper). Do not treat `""`, `0` or `false` as absent. |
| `a \|\| b`, `if (a)` | present **and** non-zero (non-empty string, non-zero number, `true`). |
| `Object.hasOwn(x, 'f')`, `'f' in x && typeof x.f === 'string'` | the field is present (non-nil pointer). `'f' in x` on a message type that does not declare `f` is simply false: check which message types declare the field (table in §13.5). |
| `toNumber(long)` | the integer value; `uint64` timestamps are seconds unless the name ends in `Ms`/`MS`. |
| `normalizeTimestamp(seconds)` | present → `time.Unix(s, 0).UTC()` formatted as `2006-01-02T15:04:05.000Z` (a present `0` gives the epoch, like TS); absent → `null`. |
| `Buffer.from(bytes).toString('base64')` | `base64.StdEncoding` (with padding). |
| JS string length / `slice(0, n)` | UTF-16 code units. Use `jsutil.TruncateUTF16(s, n)`, which never splits a surrogate pair, and `jsutil.LenUTF16(s)` for length checks (zod `.max(n)` counts UTF-16 units too). |
| `str.trim()` | `jsutil.Trim(s)`: strips the same Unicode whitespace class as `\s` below (Go's `strings.TrimSpace` differs: it trims U+0085 and does not trim U+FEFF). |
| `encodeURIComponent(s)` | `jsutil.EncodeURIComponent(s)`: percent-encode the UTF-8 bytes of every character except `A-Z a-z 0-9 - _ . ! ~ * ' ( )`, with upper-case hex. `url.PathEscape`/`QueryEscape` are **not** equivalent. |
| JS regex `\s` | Go RE2 `\s` is ASCII-only. Where TS uses `\s` on user text (`shared/whatsapp-format.ts`, link detection) use the class `[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]`. |

The `jsutil` helpers live in `internal/jsutil` (pure functions, table-tested against values produced by Node/Bun in `testdata/jsutil.json`).

Field names differ in Go: `ID` not `Id`, `URL` not `Url`, `JPEGThumbnail`, `StanzaID`, `MentionedJID`, `RowID`, `ButtonID`, `SelectedButtonID`, `SelectedID`, `ButtonParamsJSON`, `GetUrlButton()` (sic), `StaticURL`, `GroupJID`. When unsure, grep `go.mau.fi/whatsmeow/proto/waE2E`.

### 13.2 Output types

JSON key **order** is not part of the contract (tests compare decoded JSON). Key **presence** is: "optional" keys are omitted when absent, "nullable" keys are always present.

```go
type MessageReference struct {
    ID        *string `json:"id"`        // nullable
    ChatID    *string `json:"chatId"`    // nullable
    RemoteJID *string `json:"remoteJid"` // nullable: phone JID derived from the key identifiers
    LID       *string `json:"lid"`       // nullable
    FromMe    bool    `json:"fromMe"`
}

type NormalizedMessage struct {
    MessageReference
    IsGroup   bool       `json:"isGroup"`
    Sender    Sender     `json:"sender"`              // {id: nullable, name: optional}
    Timestamp *string    `json:"timestamp"`           // nullable
    Status    string     `json:"status,omitempty"`    // error|pending|sent|delivered|read|played
    ReplyTo   *ReplyTo   `json:"replyTo,omitempty"`   // {id, senderId?, …Content} (no downloadPath, no nested replyTo)
    Mentions  []string   `json:"mentions,omitempty"`
    Ad        *Ad        `json:"ad,omitempty"`        // not in TS (§29.6); {sourceType, sourceId, sourceUrl, sourceApp, title, body, ctwaClid}, each nullable
    Reactions []Reaction `json:"reactions,omitempty"` // {senderJid, fromMe, emoji, timestamp}
    Receipts  []Receipt  `json:"receipts,omitempty"`
    Content                                          // embedded, below
}

type Content struct {
    Type          string             `json:"type"` // text|image|video|audio|document|sticker|location|contact|reaction|poll|album|group_invite|system|unavailable|unknown
    Text          *string            `json:"text,omitempty"`
    Interactive   *Interactive       `json:"interactive,omitempty"`
    TemplateReply *TemplateReply     `json:"templateReply,omitempty"` // {selectedId: nullable, selectedIndex: nullable}
    Selection     *Selection         `json:"selection,omitempty"`     // {kind: button|list, id: nullable}
    Poll          *Poll              `json:"poll,omitempty"`
    Album         *Album             `json:"album,omitempty"`
    GroupInvite   *GroupInvite       `json:"groupInvite,omitempty"`
    System        *System            `json:"system,omitempty"`
    Unavailable   *Unavailable       `json:"unavailable,omitempty"`
    Media         *Media             `json:"media,omitempty"`    // all fields optional
    Location      *Location          `json:"location,omitempty"` // all fields optional; never 0,0 for missing coordinates
    Contacts      []SharedContact    `json:"contacts,omitempty"`
    Reaction      *ReactionContent   `json:"reaction,omitempty"` // {messageId: nullable, emoji}
}
```

Write the nested types from the zod schemas in `lib/chat-contract.ts` (`PollSchema`, `AlbumSchema`, `GroupInviteSchema`, `SystemMessageSchema`, `UnavailableMessageSchema`, `SelectionSchema`, `InteractiveMessageSchema`, `SharedContactSchema`), keeping their nullable/optional split. `Content` is reused for `ReplyTo` (embedded after `id` and `senderId`).

### 13.3 Unwrapping (`NormalizeContent`)

Port Baileys `normalizeMessageContent` exactly: up to **5** iterations, each replacing the message with the inner `.Message` of the **first present** wrapper among `EphemeralMessage`, `ViewOnceMessage`, `DocumentWithCaptionMessage`, `ViewOnceMessageV2`, `ViewOnceMessageV2Extension`, `EditedMessage`, `AssociatedChildMessage`, `GroupStatusMessage`, `GroupStatusMessageV2`; stop when none is present. Returns nil for nil input (callers use an empty message then).

`InteractiveContent(m)` (TS `interactiveContent`): normalize first; if none of hydrated template (`TemplateMessage.HydratedTemplate`, else `HydratedFourRowTemplate`), interactive (`TemplateMessage.InteractiveMessageTemplate`, else `InteractiveMessage`), `ButtonsMessage` or `ListMessage` is present, return the message unchanged. Otherwise `header = hydrated ?? interactive.Header ?? buttonsMessage` (exactly that precedence, even if the first has no media) and return a new message holding only the header's image, or its video (cloned with `URL = StaticURL` when `URL` is empty), or its document; else `{conversation: hydratedContentText ?? interactive.body.text ?? buttonsMessage.contentText ?? list.description ?? ""}`.

`MessageContext(m)` (TS `messageContext`): the first present `ContextInfo` in the TS order (interactive template, template, buttons, buttons response, list, list response, poll v1/v2/v3, album, group invite, image, video, audio, document, sticker, extended text, location, live location, contact, contacts array, template button reply). Copy the order from the TS file.

### 13.4 `Normalize(sessionID string, env *Envelope, ownJID string) (*NormalizedMessage, error)`

Port `normalizeWhatsappMessage` in this order:

1. `content := NormalizeContent(Info.Message)`; reference from the key (§13.6). A reference conflict returns `CONTACT_IDENTITY_CONFLICT` (TS threw; the store counts it).
2. `isGroup = chatId ends with "@g.us"`.
3. `sender.id`: `fromMe` → `ownJID`, else `key.participant`, else `null`; not `fromMe` → `key.participant`, else `chatId`. `sender.name` = `PushName` when non-empty.
4. `timestamp` from `MessageTimestamp`.
5. Content fields (§13.5) with `messageID = key.id` (enables `downloadPath`).
6. `status`: `["error","pending","sent","delivered","read","played"][Status]` when present and in range.
7. Poll: apply `PollUpdates` (history) with `ApplyPollVotes(poll, NormalizePollVotes(updates, ownJID))` (§13.8).
8. No `Message`, no stub type (0 counts as none) and no `FinalLiveLocation` → `type "unavailable"`, `unavailable {reason:"missing_content"}`, text `Message content unavailable`.
9. `FinalLiveLocation` present → `type "location"`, no text, location with only the present coordinates plus `ended: true`.
10. Stubs: `DISAPPEARING_MODE` → `type "system"`, `system {kind:"disappearing_mode", duration: <param[0] as a non-negative integer, else null>, blocked:null}`, text `Disappearing messages turned off` when the duration is 0, else `Disappearing messages setting changed`. `BLOCK_CONTACT` → `system {kind:"block_contact", duration:null, blocked: param[0]=="true" → true, "false" → false, else null}`, text `Contact blocked` / `Contact unblocked` / `Block setting changed`. The placeholder texts are in English and the UI does not show them (§29.7 entry 57).
11. `Reactions` (history) → `reactions` via §13.11, dropping entries without a sender id, or with one that PostgreSQL cannot store (§14.2).
12. `UserReceipt` (history) → `receipts` via §13.11.
13. Reply: `ctx := MessageContext(content)`; when `ctx.StanzaID` is non-empty: `replyTo = {id: StanzaID, senderId: Participant (omitted when empty), …ContentFields(NormalizeContent(QuotedMessage), messageID = "")}` (no `downloadPath` for quotes).
14. `mentions` = `ctx.MentionedJID` when non-empty.
15. `ad` (not in TS, §29.6) from `ctx.ExternalAdReply`, only when its `SourceType` is `ad` or its `CtwaClid` is not empty. Empty strings become null. `title` and `body` are cut at 1,024 UTF-16 code units; the other values are null over the limit (2,048 for `sourceUrl`, 1,024 for the rest).

`NormalizeWithThumbnails(…)` (TS `normalizeWhatsappMessageWithThumbnails`, used **only for webhook payloads**) additionally sets, when the thumbnail validates (§13.10): `media.thumbnail` from `InteractiveContent(content)`, `replyTo.media.thumbnail` from the quoted message, and `groupInvite.thumbnail` from the invite's `JPEGThumbnail`.

`IsIgnoredChatMessage(info)`: stub types `E2E_ENCRYPTED`, `E2E_ENCRYPTED_NOW`, `BIZ_PRIVACY_MODE_INIT_FB`, `BIZ_COEX_PRIVACY_INIT`, `CHAT_PSA`, `BIZ_COEX_PRIVACY_TRANSITION`, `BIZ_PRIVACY_MODE_TO_FB`, `BIZ_BOT_1P_MESSAGING_ENABLED`, `BIZ_CUSTOMER_3PD_DATA_SHARING_OPT_OUT_MESSAGE`, and every group or community notice without content. `RevokedMessageKey(info)`: stub `REVOKE` → the key with `id = params[0]` when non-empty.

### 13.5 Content fields (`ContentFields(sessionID, messageID, m)`)

Port `normalizeMessageContentFields`. First, interactive: if `NormalizeInteractive(m)` returns details, recurse on `InteractiveContent(m)` and return `{…inner, interactive: details, text: details.text ?? inner.text}`. Otherwise start from `{type:"unknown"}` and take the **first** matching branch:

| # | Condition | Result |
|---|---|---|
| 1 | `ButtonsResponseMessage` or `ListResponseMessage` present | `type "text"`, `text = buttons.SelectedDisplayText ?? list.Title ?? ""`, `selection {kind: "button"\|"list", id: SelectedButtonID ?? SingleSelectReply.SelectedRowID ?? null}` |
| 2 | poll creation v1, v2 or v3 present | `type "poll"`, `text = poll.name`, `poll` (§13.8) |
| 3 | `AlbumMessage` | `type "album"`, `album {expectedImageCount, expectedVideoCount}` (absent → 0), text `Media album` |
| 4 | `GroupInviteMessage` | `type "group_invite"`, `text = Caption` when present, `groupInvite {groupJid: GroupJID ?? null, name: GroupName ?? null, expiresAt: InviteExpiration (seconds) ?? null, url: "https://chat.whatsapp.com/<code>" only when the code matches ^[A-Za-z0-9_-]+$, else null, thumbnail: null}` |
| 5 | `PlaceholderMessage.Type == MASK_LINKED_DEVICES` | `type "unavailable"`, `unavailable {reason:"linked_device"}`, text `Message unavailable on this linked device` |
| 6 | `TemplateButtonReplyMessage` | `type "text"`, `text = SelectedDisplayText ?? ""`, `templateReply {selectedId: SelectedID ?? null, selectedIndex: SelectedIndex when present, else null}` |
| 7 | `Conversation` present (even `""`) or `ExtendedTextMessage` present | `type "text"`, `text = Conversation ?? ExtendedTextMessage.Text ?? ""` |
| 8 | image, video, audio, document or sticker (first present, in that order) | `type` = that kind; `media {mimeType (when non-empty), size = FileLength (when present), fileName (documents only), duration = Seconds (video/audio only, when present), voice = PTT ?? false (audio only), downloadPath (when messageID != "")}`; `text = Caption` when present (image, video, document) |
| 9 | `LocationMessage` or `LiveLocationMessage` | `type "location"`, `location {latitude, longitude (each only when present and finite, because JSON has no NaN), name, address, url (location only, each only when non-empty)}` |
| 10 | `ContactMessage` or `ContactsArrayMessage` | `type "contact"`, `contacts = [NormalizeVcardContact(c)…]` (§13.9) |
| 11 | `ReactionMessage` | `type "reaction"`, `reaction {messageId: Key.ID ?? null, emoji: Text ?? ""}` |

`downloadPath` = `/api/v1/session/<jsutil.EncodeURIComponent(sessionID)>/message/<jsutil.EncodeURIComponent(messageID)>/media/base64` (TS `encodeURIComponent`: use `jsutil.EncodeURIComponent`, §13.1; `url.PathEscape` leaves characters such as `:` and `@` unescaped that JS escapes).

### 13.6 Message reference

`NormalizeReference(key Key) (MessageReference, error)` (TS `normalizeMessageReference`): `phone, lid, err := jidutil.ContactIdentifiers(jidutil.MessageContactIdentifiers(key)...)`; `id = key.ID` (null when empty), `chatId = key.RemoteJID` (null when empty), `remoteJid = phone + "@s.whatsapp.net"` or null, `lid` or null, `fromMe`. Groups therefore always have `remoteJid: null, lid: null`. The docs promise these semantics to webhook consumers (`webhook-payloads.ts`): never derive a phone from a LID.

### 13.7 Interactive messages (`NormalizeInteractive`)

Port `normalizeInteractiveMessage` exactly. Inputs: hydrated template, interactive message (template or plain), `ButtonsMessage`, `ListMessage`; none → nil.

- Buttons, in this order: legacy `ButtonsMessage.Buttons` (`kind: reply` when `ButtonText` is present else `unsupported`, `text: ButtonText.DisplayText ?? null`, `id: ButtonID ?? null`, `url: null`); hydrated buttons (`UrlButton` → `url` kind when the URL is safe, else `unsupported`; `QuickReplyButton` → `reply` with its `ID`; `CallButton` → `unsupported`; `text: DisplayText ?? null` in the three); native flow buttons (parse `ButtonParamsJSON`; malformed JSON → `{kind:"unsupported", text:null, id:null, url:null}`).
- Native flow `review_and_pay`: validate the payment params (all of: `reference_id` trimmed non-empty; `currency` `^[A-Z]{3}$`; `total_amount {value: integer ≥ 0, offset: integer > 0}`; `order.items[] {name: trimmed non-empty, quantity: integer > 0}`; `payment_settings[] {type, pix_dynamic_code?: {code: trimmed non-empty}}`). The first valid one with a `pix_dynamic_code` setting becomes `payment {referenceId, currency, totalAmount, items, pixCode}` (trimmed values, as zod's `.trim()` outputs); any other → an unsupported button.
- Other native flow buttons: params must have a string `display_text`, optional string `id` and `url` (else unsupported). `cta_url` with a safe URL → `url` kind; `quick_reply` → `reply`; anything else → `unsupported`.
- Safe URL (zod `z.url({protocol:/^https?$/})`): parses, scheme `http`/`https`, non-empty host. Keep the **original** string.
- `text = hydratedContentText ?? interactive.body.text ?? buttons.contentText ?? list.description` (may be absent); `title = hydratedTitleText ?? interactive.header.title ?? buttons.text ?? list.title ?? null`; `footer = hydratedFooterText ?? interactive.footer.text ?? buttons.footerText ?? list.footerText ?? null`.
- Return nil when there is no text, title, footer, payment, button, list section or header media (image/video/document).
- `list` (when a `ListMessage` exists): `{buttonText: ButtonText ?? null, sections:[{title ?? null, rows:[{id: RowID ?? null, title ?? "", description ?? null}]}]}`.

### 13.8 Polls

- `NormalizePoll(m)`: first present of `PollCreationMessage`, `V2`, `V3` → `{name ?? "", selectableOptionsCount ?? 0, options:[{name: OptionName ?? "", hash: base64std(sha256(OptionName)), votes:0}], votes:[]}`.
- `NormalizePollVotes(updates, ownJID)`: for each update, `voterId = key.fromMe ? ownJID : (key.participant without its device ?? key.remoteJid)`; skip when the voter or the vote is missing; `selectedOptions` = base64std of each selected option hash; `timestamp` = ISO of `SenderTimestampMS` when finite and > 0, else null. A voter ID that PostgreSQL cannot store counts as missing (§14.2).
- `ApplyPollVotes(poll, votes)`: one current vote per voter, **keeping first-seen order** (JS `Map` semantics: an update keeps the voter's position, a new voter is appended); skip an update when the previous vote has a timestamp and the new one has none or is older (compare ISO strings); empty selections are kept (they mean "vote removed"); recompute each option's `votes` as the number of current votes whose `selectedOptions` contain the option `hash`.
- Live votes come from `cli.DecryptPollVote` (§12.9) and are wrapped as `waWeb.PollUpdate{PollUpdateMessageKey: <vote message key>, Vote: <decrypted>, SenderTimestampMS: <pollUpdateMessage.SenderTimestampMS>}` so the same functions apply.

### 13.9 vCards

Port `lib/vcard.ts` line by line (`contactText`, `unescapeVcard`, `splitVcard` with quote and backslash handling, `parseVcard`, `normalizeVcardContact`, `createVcard`). Key rules: unfold lines (`\r\n?` → `\n`, then remove `\n` followed by space or tab); first line `BEGIN:VCARD` and last `END:VCARD` (case-insensitive) or `parsed: null`; nested `BEGIN`/`END` or any `ENCODING=` parameter → `parsed: null`; only `FN`, `N`, `TEL`, `EMAIL`, `ORG` are read (group prefixes like `item1.TEL` allowed); `TEL` parameters without `=` count as `TYPE`; `TYPE` values split on `,`, trimmed, upper-cased, de-duplicated in first-seen order; `WAID` kept only when all digits; `tel:`/`mailto:` prefixes removed; `name ??= structured name from N` (prefix given additional family suffix). `name` of the contact = `contactText(displayName) ?? parsed.name ?? null`. `createVcard` (used when **sending** a contact, §15) must produce byte-identical output to TS, including the `TEL;type=CELL;type=VOICE;waid=<n>:+<n>` line and the 400 errors `Contact must have a phone-number WhatsApp JID` and `Contact URL must not contain line breaks`. The examples in `webhook-payloads.ts` are good test cases.

### 13.10 Thumbnails, link previews and link detection

- **`ExtractChatThumbnail(b []byte) *Thumbnail`** (TS `extractChatThumbnail`): reject empty input or more than 262,144 bytes; acquire the media-processing semaphore **without waiting** (full → return nil); `image.DecodeConfig` must report `jpeg` with width and height > 0 and width × height ≤ 16,777,216; then fully decode with `image/jpeg` (catches truncated files); return `{mimeType:"image/jpeg", base64: base64std(original bytes), width, height}`. Any failure returns nil and never fails ingestion. (Baileys sometimes delivered base64 strings or serialized Buffers; whatsmeow always gives bytes, so only the bytes branch is needed.)
- **`ExtractMessageThumbnail(m)`**: first present of image, video, document, sticker, location, live location; only image, video, document, location and live location carry `JPEGThumbnail` (a sticker yields nil, as in TS).
- **`ExtractReplyThumbnail(m)`**: `ExtractMessageThumbnail(InteractiveContent(NormalizeContent(MessageContext(m).QuotedMessage)))`.
- **`ExtractLinkPreview(m)`** (TS `extractChatLinkPreview`, uses only metadata WhatsApp attached, never fetches): `ext := NormalizeContent(m).ExtendedTextMessage`; `matched = trim(MatchedText)` must be non-empty and contained in `Text`; parse it as a URL: scheme `http`/`https`, no user info, non-empty host; `title = truncateUTF16(trim(Title), 512)` or null; `description = truncateUTF16(trim(Description), 2048)` or null; `thumbnail = ExtractChatThumbnail(JPEGThumbnail)`; all three empty → nil. `url` is the WHATWG `href`: lower-case scheme and host, and path `/` when empty.
- **`HasWhatsAppLink(text)`**: port `parseWhatsAppText` from `shared/whatsapp-format.ts` (the frontend uses the same file, so both sides must agree) and return whether any `link` part exists at any depth. Code spans (```` ``` ```` and `` ` ``) hide links; bold/italic/strike recurse. Use the Unicode whitespace class from §13.1 in place of `\s`, keep the alternation order (Go RE2 is leftmost-first like JS for non-POSIX regexps), port `linkText` (trailing punctuation and unbalanced closing brackets are trimmed) and require a parseable URL without user info. Add the frontend's test cases for this file to the Go table test.

### 13.11 Update, reaction and receipt payloads

Used for webhooks (§17.6), ported from the TS functions of the same names:

- `NormalizeMessageUpdates(items, ownJID)` → `{messages:[{…reference, status?, pollVotes?, location?}]}`; `location` only for a final live location: `{latitude: <value or null>, longitude: <value or null>}`.
- `NormalizeMessageReactions(items, ownJID)` → `{reactions:[{…reference of the target, sender:{id: reaction.key.fromMe ? ownJID : (participant ?? remoteJid) ?? null, fromMe}, emoji: text ?? "", timestamp: ISO of SenderTimestampMS/1000 or null}]}`. Here `reaction.key` is the key of the reaction message itself: Baileys sets `reaction.key = message.key`, while the `ReactionMessage.Key` proto names the target.
- `NormalizeMessageReceipts(items)` → `{receipts:[{…reference, recipientId, deliveredAt, readAt, playedAt}]}`; each time is ISO when > 0, else null.

A reference conflict on one item drops that item and logs warn `Dropped webhook item with conflicting identifiers`; the rest of the batch is still forwarded.

### 13.12 Stored content and `webhookMessage`

**`wa_messages.content`** (written by the chat store, §14.2, TS `storeChatMessage`) is `Normalize(…)` (without webhook thumbnails) plus:

| Key | Value |
|---|---|
| `reactionVersions` | only when `reactions` exist: `{<senderJid>: <timestamp or null>}` |
| `linkPreview` | `ExtractLinkPreview(Info.Message)` or `null` (always present) |
| `location` | `{…location, thumbnail: ExtractMessageThumbnail(InteractiveContent(m)) or null}` or `null` (always present) |
| `replyTo` | when present: `{…replyTo, fromMe: <bool or null>, media: {…replyTo.media, thumbnail: ExtractReplyThumbnail(m) or null}}` (`media` only when the quote has media). `fromMe` is `true` when the normalized quoted sender equals the normalized own JID, `false` when it equals one of the message key identifiers, else `null`. |
| `liveReceived` | `source == "live" && !fromMe` |
| `groupInvite.thumbnail` | the invite thumbnail (TS sets it before storing) |

Model it as a Go struct `chat.StoredContent` (embedding `normalize.NormalizedMessage` plus the extra fields) and decode it tolerantly (unknown keys ignored, wrong types treated as absent, as TS's `typeof` checks do).

**`WebhookMessage(n, ref)`** (TS `webhookMessage`): the normalized message (with webhook thumbnails) where `id = ref.ID or null`, plus `messageId = ref.MessageID or n.id`, plus `conversationId = ref.ConversationID or null`. `ref == nil` when nothing was stored (status broadcasts, protocol envelopes, reactions, ignored stubs).

### 13.13 Tests

- **Golden fixtures** in `internal/wa/normalize/testdata/`: one JSON file per case with the input envelope (protojson of `WebMessageInfo` plus the alt fields) and the expected normalized output. Cover at least: text, extended text with link preview, reply with quoted image, image with caption and thumbnail, voice note, document with file name, sticker, location, live location, final live location, contact, contacts array (including the `FN:undefined` example), reaction, poll creation v3 with history votes, buttons response, list response, template button reply, hydrated template with URL/quick-reply/call buttons, native flow with `cta_url`, `quick_reply`, malformed JSON and `review_and_pay` (valid and invalid), list message, album, group invite (valid and invalid code), placeholder (linked device), disappearing-mode stub (0 and 86400), block stub, revoke stub, missing content, ephemeral- and view-once-wrapped media, DSM-unwrapped outbound message, a group message (null `remoteJid`/`lid`), and a LID-addressed DM with a phone alt. `testdata/changes.json` lists the values that differ from TS on purpose; each one needs a §29 entry.
- Generate the expected outputs **from TS** where possible: a small Bun script in `tools/ts-golden/` (how to run it: §26.5) that feeds the same inputs (protobuf bytes decoded with Baileys' `proto.WebMessageInfo.decode`) through `normalizeWhatsappMessage` and writes JSON. Commit the outputs; the Go test compares decoded JSON with `cmp.Diff`. This is the strongest parity check in the project; do it in M5 (§27).
- Unit tests for `NormalizeContent` (5-level limit), `ApplyPollVotes` ordering and timestamp rules, `parseVcard` edge cases, `ExtractChatThumbnail` (non-JPEG, truncated JPEG, oversized, pixel limit) and `HasWhatsAppLink`.
---

## 14. Chat domain

Reference: `lib/chat-store.ts`, `lib/chat-identity.ts`, `lib/chat-dto.ts`, `lib/chat-contract.ts`, `lib/chat-cursor.ts`, `lib/chat-contact-enrichment.ts`, `lib/chat-retention.ts`, `lib/session-deletion.ts`, `modules/{conversations,conversation-messages,contacts,conversation-labels,quick-messages,chat-library,whatsapp-messages,sessions}/*`, and the frontend contract `src/lib/chat/schemas.ts`.

`internal/chat` owns everything stored about conversations: ingestion rules (called by the engine through `wa.MessageSink`), the REST read and write endpoints of the chat UI, DTOs and cursors. `internal/sessions` owns session CRUD and data cleanup (§14.10).

### 14.1 Identity rules (`chat/identity.go`)

A private contact can be known by a phone JID (`…@s.whatsapp.net`), a LID (`…@lid`), or both. Port `lib/chat-identity.ts` exactly:

- `conversationIdentityWhere(jid)`: normalize; when the JID is private, a conversation matches if its own `jid` equals it **or** its contact has `jid` equal, `phone_number` equal to the phone, or `lid` equal to the LID. Write it once as SQL (a `LEFT JOIN wa_contacts` with those predicates) and reuse it in every query that TS builds with this helper (`updateChatMessage`, `storeChatReaction`, `deleteChatMessages`, `findLegacyMessage`, presence typing, message filters).
- **`ensureContact(tx, sessionID, jid, fields, aliases)`** (TS `ensureChatContact`), always called under the session lock:
  1. `identifiers = ContactIdentifiers(jid, aliases…)` (409 conflict propagates).
  2. Load candidates: contacts of the session whose `jid` is in `{normalized jid} ∪ {private aliases}`, or whose `phone_number`/`lid` equal the identifiers; order by `created_at, id`.
  3. `combined = ContactIdentifiers(all those JIDs plus every candidate's jid/phone/lid)` (conflict → 409).
  4. No candidate → insert `{jid, phone_number, lid (combined), fields…}`; `changed = true`.
  5. Load **non-group** conversations whose `contact_id` is a candidate or whose `jid` is any candidate JID. More than one → 409 conflict (two histories would have to be merged; TS refuses and preserves both).
  6. `existing` = the candidate linked to that conversation, else the oldest candidate; the others are `redundant`. Merge into `existing`, field by field exactly as TS (`isSaved` OR of all; `email`, `annotations`, `localName` from the first saved redundant; `name`, `pushName` from the first redundant that has one; `avatarUrl` from the first that has one, with `avatarCheckedAt` reset to NULL when `fields.avatarUrl` changes it), then apply `fields` and `combined`.
  7. Redundant contacts: move their conversations to `existing` (`revision + 1`), then delete them.
  8. `changed` = redundant contacts existed or any merged value differs; if changed, bump `revision` on `existing` and on all its conversations.
- **`changeNumber(tx, sessionID, from, to, lid)`** (not in TS): `StoreMessage` calls it before `ensureContact` when `Envelope.OldNumber` is set. The contact and the chat of the old number take the new one, and a contact that already has it is merged in. Nothing changes when both numbers have a chat, or when one of the contacts has another LID; `ensureContact` then treats the message like any other of the new number, so it is stored in the chat of that number or gives the conflict above.
- `CONTACT_IDENTITY_CONFLICT` is an `*apperr.Error` with status 409 and code `CONTACT_IDENTITY_CONFLICT`. Batch callers (`StoreContacts`, history) count it as a conflict and continue.

### 14.2 Chat-store writes (`chat/store.go`)

Every function below runs in **one transaction holding the session lock** (`db.LockXact(ctx, tx, sessionID)`, §7.4), publishes `ChatChange`s **after** commit, and never does network or storage I/O inside the transaction (thumbnail validation happens before the transaction starts). Port each from `lib/chat-store.ts`:

**Text that PostgreSQL refuses.** `text` and `jsonb` take neither a NUL (`\u0000`) nor bytes that are not UTF-8, and one of them would refuse the whole row. Any contact can send both. `internal/pgtext` handles them:

- **Text** is stored with U+FFFD for each NUL and each such byte: the text columns of a message and its media (`normalizeStored`), every string in `content` (`marshalContent`), and the names of a contact (`ensureContact`). The cleaning works on the result of the normalizer, so the caller's protobuf stays as it is, `raw_content` has the original, and the hash of a poll option still matches its votes. The JSON is cleaned by escape sequence: a text with the six characters `\u0000` does not change.
- **Identifiers** that name a message, a chat, a contact or a sender are never cleaned, because two of them could become equal and a later receipt would not find the message. A message with such an ID, chat or sender is refused with a final error, and so is such a contact. An update or a reaction for such a message ID is a no-op, because no message is stored under it. The other JID of a chat or a sender (`RemoteJIDAlt`, `ParticipantAlt`) and the addressing mode only help to find the contact, so a bad one is left out and the message is stored. Inside a message, a quote loses such an ID and keeps its content, and a reaction or vote of such a sender is left out. IDs that are only shown, such as mentions, are cleaned with the rest of `content`.

whatsmeow's own tables follow the same rules (§12.4).

**`StoreMessage(ctx, sessionID, env, source, ownJID, clientRequestID)`** (TS `storeChatMessage`), returns the stored row reference or nil:

1. Skip (nil) without a key id or remote JID, for ignored stubs (§13.4), for status broadcasts.
2. A `REVOKE` stub → `UpdateMessage(revoked key, deleted)`; return nil.
3. `content = InteractiveContent(message)`. A `protocolMessage` with a key id: type 0 (`REVOKE`) → `UpdateMessage(key with the envelope's remoteJid, deleted)`; type 14 (`MESSAGE_EDIT`) with `editedMessage` → `UpdateMessage(key, {message: editedMessage})`; return nil in every protocol case. A live one from another person changes only that person's own message; a group admin (`Envelope.ByGroupAdmin`, asked with `GetGroupInfo`) can also delete the messages of others (§29.7, entry 81).
4. Normalize; before the transaction compute the invite thumbnail, link preview, location thumbnail, media thumbnail and reply thumbnail (§13.10), and `replyFromMe` (§13.12).
5. A reaction (`reactionMessage` with a key id) → `StoreReaction(target = {reaction key, remoteJid = envelope remoteJid}, {senderJid: sender.id or jid, fromMe, emoji, timestamp})`; return nil.
6. Transaction:
   - Private chats: `ensureContact(jid, pushName when inbound and non-empty, aliases = MessageContactIdentifiers(key))`. `canonicalJID = contact.jid` (or the chat JID for groups).
   - `source == history` and a deletion receipt exists for any of the contact's JIDs: drop the message (return nil) unless the conversation exists again **and** the message timestamp is newer than the receipt's `history_before` (resurrection protection).
   - Upsert the conversation by `(session_id, jid = canonicalJID)`: create with `is_group = !private`, `contact_id`; update `contact_id` when known.
   - Existing message with the same `(session, conversation, message_id)`: if a `clientRequestID` is given and differs, set it (`revision + 1`, conversation `revision + 1`, changed); otherwise unchanged (report `contactChanged`).
   - Insert the message: `from_me`, `sender_jid`, `sender_name`, `type` (`reaction` stored as `unknown`), `text`, `has_link = linkPreview != nil || HasWhatsAppLink(text)`, `status` = the proto status (nullable), `sent_at` = timestamp, `order_at = sent_at ?? now`, `raw_content` (§12.8), `content` (§13.12), `client_request_id`.
   - Media kinds with normalized media: insert `wa_message_media` with `kind = type`, MIME, file name, `size`/`duration` only when finite, ≥ 0 and ≤ 2^53−1, `voice`, `width`/`height` only when integers in 1..2^31−1 (image, video, sticker), and the validated thumbnail columns.
   - Conversation: when the new message is newer (`order_at` greater, or equal with a greater `id`) set `last_message_id`, `last_activity_at`; for `source == live`, inbound, listed chat: `unread_count + 1`; `revision + 1`.
7. After commit: changed and a listed chat → publish `{ConversationID, ContactID, MessageID, Source}`; else if only the contact changed → publish `{ConversationID, ContactID}`.

**`UpdateMessage(ctx, sessionID, key, update, ownJID)`** (TS `updateChatMessage`), `update` = `{Status *int, Deleted bool, Message *waE2E.Message (edit), MessageNil bool, PollUpdates []*waWeb.PollUpdate, FinalLiveLocation *waE2E.LiveLocationMessage}`:

- Find the message by `message_id = key.id` and `conversationIdentityWhere(key.remoteJid)`; none → no-op.
- `status = max(stored, new)` (nil-aware). `deleted = Deleted || MessageNil`. Edit → normalize `{key, message}` and its link preview (computed before the transaction). Poll updates apply only when the stored content has a poll and the message is not deleted. A final live location applies only when not deleted.
- Nothing changed → no-op. Otherwise update in one statement: deleted → `deleted_at = now, text = NULL, has_link = false, content = {}, raw_content = {"v":1,"key":…}`; edit (not deleted, not previously deleted) → `text`, `has_link`, `content = {…edited, replyTo: edited.replyTo ?? previous.replyTo ?? null, ad: edited.ad ?? previous.ad (left out without one), location: {…, thumbnail} or null, linkPreview, reactions/reactionVersions/liveReceived from the previous content}`, `edited_at = now`, `raw_content` with the edited message; poll or final location (neither deleted nor edited) → merge into the previous content (final location also sets `type = location`, `text = NULL`, `has_link = false`, `location.ended = true`, `location.thumbnail = null`); always `revision + 1` and conversation `revision + 1`.
- Publish `{ConversationID, MessageID, Source: update}`.

**`StoreReaction(ctx, sessionID, target, r)`** (TS `storeChatReaction`): find the target as above; missing or deleted → no-op. Ignore the update when the stored `reactionVersions[sender]` is a string and the new timestamp is not newer (ISO string comparison). Replace the sender's previous reaction; keep it only when `emoji != ""`; set `reactionVersions[sender] = timestamp`; bump revisions; publish `{ConversationID, MessageID, Source: update}`.

**`DeleteChatMessages(ctx, sessionID, jid)`** (TS `deleteChatMessages`, WhatsApp "clear chat"): conversation by identity; tombstone every non-deleted message (`deleted_at = now, text = NULL, raw_content = {}, content = {}, revision + 1`); `unread_count = 0`, `revision + 1`; publish one message change per tombstoned message (listed chats only).

**`StoreContacts(ctx, sessionID, contacts)`** (TS `storeContacts`): per contact with a private id: `ensureContact(jid, {name if given, pushName = notify if given, avatarUrl: null when imgUrl == "removed", unchanged for "changed"}, aliases = [lid, phoneNumber])` in its own transaction; conflicts are counted; publish the contact; then in a second transaction bump `revision` on its conversations and publish each non-group conversation. Returns `{processed, conflicts}`.

**`StoreChatSummaries(ctx, sessionID, chats)`** (TS `storeChatSummaries`): per private chat id: `ensureContact(jid, {name} when given)`; when a deletion receipt exists for any of the contact's JIDs and the conversation does not exist, skip; otherwise upsert the conversation (`contact_id`, `revision + 1` on update); publish `{ConversationID, ContactID}`.

**`EnrichContactPhones(ctx, sessionID, lookup, lids)`** (TS `enrichContactPhones`): page through contacts with `phone_number IS NULL` and a LID (restricted to `lids` when given), 100 at a time by `id`; for each, `pn = lookup(lid)`; a valid phone → conditional update `WHERE id = … AND lid = … AND phone_number IS NULL` (a unique violation means another contact owns the phone: log and skip, never merge here); on success bump revisions and publish the contact and its conversations. Errors per contact are logged (`Post-sync contact phone enrichment failed`) and do not stop the loop.

**`FindRawMessage(ctx, sessionID, waID, chatJID)`** (TS `findLegacyMessage` + `rawContent`): up to two matches by `message_id` (and by conversation identity when `chatJID` is given); two → 409 `AMBIGUOUS_MESSAGE_ID` "AMBIGUOUS_MESSAGE_ID: specify the conversation"; returns the decoded envelope and the row ids.

### 14.3 Ordering, unread counts and read state

- Message order everywhere is `(order_at, id)`. `order_at` = WhatsApp timestamp, or insertion time when missing. UUIDv7 ids make ties stable. `ClearSessionMessages` (§14.10) first copies the ids and revisions of the messages and their media to `wa_message_ids`. For a history message, `insertMessage` takes them back for the same `(conversation, WhatsApp id)` and goes on from the old revisions, because the web app keeps the copy with the highest one (§29.7, entry 87).
- **Unread** counts only messages with `from_me = false` and `content->>'liveReceived' = 'true'` (history imports never count as unread).
- `ReadConversation(conversationID, messageRecordID)` (TS `readConversation`): 404 `Message not found` when the conversation (listed) or message is missing; ignore when the message is not after the current `(last_read_order_at, last_read_message_id)`; otherwise recount unread messages after it and set `last_read_message_id`, `last_read_order_at`, `unread_count`, `revision + 1`.
- `SetReadState(conversationID, read)` (TS `setConversationReadState`): needs the latest message (404 `Message not found`); `read` → unread 0 and last-read = latest; `!read` → `unread_count = max(1, current)` and last-read NULL.
- Neither sends read receipts to WhatsApp (TS did not).

### 14.4 Conversation deletion receipts

`DELETE …/conversations/{id}` (TS `deleteConversation`):

1. Transaction holding `media:<session>:<conversation>` (§16.4) **then** the session lock (lock ordering, §7.4).
2. An existing receipt for the conversation → return it (idempotent).
3. Missing or unlisted conversation → 404 `Conversation not found`.
4. `storages` = distinct non-null `wa_message_media.storage` values plus the configured storage name (`local` for `fs`, `s3`), even when persistence is off.
5. Insert `wa_conversation_deletions {conversation_id, session_id, jid, deleted_at = now, history_before = max(last_activity_at, now), storages, files_deleted_at = now when storages is empty}`; delete the conversation (cascades messages, media rows, label links). `changeNumber` (§14.1) later moves the receipt to the new number of the contact.
6. Publish `{DeletedConversation: {ConversationID, DeletedAt}}`; run the conversation media cleanup once inline (§16.7); respond `{conversationId, mediaCleanup: "complete"|"pending"}`.

History sync and chat summaries consult these receipts (§14.2). They are deleted with the session.

### 14.5 DTOs (`chat/dto.go`)

Port `lib/chat-dto.ts` against `lib/chat-contract.ts`. Rules:

- Go structs with fields in the zod schema order (makes golden files readable; order is still not contractual). Nullable fields are pointers **without** `omitempty`; optional fields use `omitempty`.
- `ContactDTO`: row fields plus `displayName = localName || name || pushName || phoneNumber || jid` (first non-empty) and ISO timestamps.
- `MediaDTO`: `messageRecordId` = the row's `message_id`; `thumbnail` only when `thumbnail_base64` is set and the MIME is `image/jpeg`; `contentPath = /api/v1/session/<encodeURIComponent(sessionId)>/conversations/<conversationId>/media/<mediaId>/content`. That route does not serve the groups of a session that ignores them, so group history (§14.7) points `contentPath` to `/api/v1/session/<sessionId>/message/<messageId>/media/binary` instead, with both ids URL-encoded.
- `MessageDTO`: deleted messages expose `text: null`, `hasLink: false`, `media: null`, `replyTo: null`, `location: null`, every content object `null`, no `ad`, and empty `contacts`, `mentions`, `reactions`. `ad` is left out when there is none, and an edit without one keeps it. Otherwise the content objects come from `content` (§13.12) with `?? null` defaults; `sender = {jid: sender_jid, name: sender_name}`; `status` from the integer via §13.4's table or null; `replyTo = {messageRecordId: null, messageId: reply.id, senderJid: reply.senderId ?? null, fromMe: reply.fromMe ?? null, type (reaction → unknown, missing → unknown), text ?? null, contacts (only for contact replies, else []), media: {mimeType, fileName, thumbnail} or null}`; `contacts` only for `type == contact`.
- A **listed chat** (`db.ListedChat`) is one that the web app shows: a private conversation, or a `@g.us` group while the session's `ignore_groups` is off (§29.7, entry 81). Broadcast lists and newsletters also have `is_group = true` and are never listed.
- `ConversationDTO` (listed chats only): `labelIds` (label links), contact DTO or null, `displayName = contact.displayName ?? group name ?? jid`, `avatarUrl = contact.avatarUrl ?? null`, `isGroup`, `lastMessage` (the row `last_message_id` with its media, unless the caller asks for no last message), `lastReadMessageRecordId = last_read_message_id`.
- `LibraryEntryDTO`: `{message, conversation:{id, sessionId, displayName, avatarUrl}}`.
- Load DTOs in batches (one query for conversations, one for contacts, one for last messages with media, one for label links) instead of TS's per-row queries. The output must be identical.
- `testdata/contracts/*.json` (§26.4) are written from these DTOs and validated by the frontend zod schemas.
- **Values that the web app refuses** ([#75](https://github.com/benalexb/zappaz-go/issues/75)). The sender controls most values of a message, and one that a zod schema does not allow made the whole page fail. The mapper leaves them out, so messages that were stored before load too (`internal/chat/readable.go`). The stored document and the webhooks keep what WhatsApp sent.
  - A link that a browser cannot open: no `linkPreview`, and a button becomes `unsupported` without a `url`. Go's `url.Parse` takes many of those, such as a port above 65535.
  - A coordinate outside ±90 or ±180, a time whose year does not have four digits, and a duration above `Number.MAX_SAFE_INTEGER` become `null`. `orderAt` cannot be `null` and becomes the last time of the year 9999.
  - A payment with a number above `Number.MAX_SAFE_INTEGER` and a thumbnail without a size are left out.
- The web app goes on with what it still cannot read. A link that this browser refuses becomes `null`, and the message stays. An unreadable `lastMessage` shows as type `unknown`, because the list leaves out a chat without a last message. Any other unreadable entry of a page is left out, with a warning in the console (`readableEntries`). A page without any readable entry still fails, because then the app and the server do not fit together.

### 14.6 Cursors (`chat/cursor.go`)

Port `lib/chat-cursor.ts`: `encode(scope, id, value *string) = <base64url(JSON {scope,id,value})>.<base64url(HMAC-SHA256(CLIENT_SECRET, data))>` (no padding). `decode(cursor, scope)`: empty → none; more than 4,096 characters, not exactly two dot-separated parts, a bad signature (constant-time compare), invalid JSON, a non-UUID `id`, or a different `scope` → 400 `BAD_REQUEST` "Invalid pagination cursor". The scope is the JSON array TS builds (for example `["messages", sessionId, conversationId]`); build it with `json.Marshal` of a `[]any`. Cursors are opaque and only round-trip through this server, so byte equality with TS is not needed.

### 14.7 Read endpoints

All return `{status:"success", data, …}` exactly as TS. Query schemas: `limit` coerced integer 1–100 (default 50), `cursor`/`before`/`after` ≤ 4,096 characters, `q` ≤ 200 characters (default `""`).

| Endpoint (TS function) | Filter and order | Response extras |
|---|---|---|
| list conversations (`listConversations`) | listed chats, **with at least one message**, optional `labelId`; `q` matches (case-insensitive `ILIKE`, with `%`, `_`, `\` escaped) the conversation `jid` or the contact's `local_name`, `name`, `push_name`, the group's name, and (case-sensitive `LIKE`) `phone_number`, `lid`; order `last_activity_at DESC NULLS LAST, id DESC`; keyset on `(last_activity_at, id)` with the NULLS LAST branch exactly as TS; scope `["conversations", sessionId, q, labelId|null]` | `page {hasMore, nextCursor}` |
| get conversation (`getConversation`) | listed chat | 404 `Conversation not found` |
| list messages (`listMessages` → `listMessagePage`) | conversation must exist; `before` (default, newest first) or `after` (forward), mutually exclusive (400 `before and after are mutually exclusive`); keyset on `(order_at, id)`; the page is returned **ascending** | `page {hasMore, nextCursor}`, `boundaries {first, last}` (cursors of the first and last returned rows) |
| list members (`ListMembers`) | listed group, session enabled and connected; asks WhatsApp with `GetGroupInfo` (§12.15) and adds the names of the contacts | `[]MemberDTO {jid, phoneNumber, lid, name, isAdmin, isMe}`; a private conversation → 400 |
| get message (`getChatMessage`) | listed chat | 404 `Message not found` |
| list media (`listMedia`) | not deleted, non-group, has media of `kind` (`gallery` = image, video, audio, document); `gallery` orders `DESC`, other kinds `ASC` | `count`, `page` |
| library (`listLibrary`) | not deleted, listed chats, optional `conversationId` (must exist); `kind`: `media` (image, video, plus audio when a conversation is given; media row required), `document`, `link` (`has_link`), `all` (links or media types with a media row); order `order_at DESC, id DESC` | `count`, `page` |
| saved contacts (`listContacts`) | `is_saved`; `q` matches `COALESCE(NULLIF(local_name,''), NULLIF(name,''), NULLIF(push_name,''), phone_number, jid)`, `jid`, `phone_number` or `lid` with `ILIKE`; order by that expression then `id`; keyset `(expr, id) > (value, id)` | `page` |
| API messages (`getMessages`, `GET /api/v1/session/{id}/messages`) | filters `conversationId`, `phoneNumber` (`^\d{1,15}$`), `lid` (`^\d+@lid$`), `jid` (`^\d+@(s\.whatsapp\.net|lid)$`), each applied with `conversationIdentityWhere` (AND); non-group; same paging as list messages | same as list messages |
| group messages (`listGroupMessages`, `GET /api/v1/session/{id}/group/{jid}/messages` and MCP `list_group_messages`) | the group conversation with that `jid` (`^[\d-]+@g\.us$`, ≤ 128 characters) must exist in the session, else 404 `Group not found`; same paging as list messages; scope `["group-messages", sessionId, jid]` | same as list messages |
| API message by WhatsApp id (`getMessageById`) | at least one filter (400 `At least one conversation filter is required`) | `{status, data: MessageDTO}`; 404 `Message not found` |

Write these as hand-written SQL in `chat/queries.go` with a test per branch (the dynamic keyset/filter combinations do not fit sqlc well, §7.1). Index usage: check `EXPLAIN` for the conversation list and message pages with 100k messages in a test database; each must use the indexes in §7.2.

### 14.8 Writes from the chat UI

| Endpoint (TS) | Rules |
|---|---|
| create conversation (`createConversation`) | body is exactly one of `{contactId: uuid}` (strict) or `{phoneNumber}` (cleaned like `SaveContactSchema`). Under the session lock: load the contact or `ensureContact(<phone>@s.whatsapp.net)`; non-private → 404 `Contact not found`; an existing conversation by identity → `created: false`; else insert. Publish; respond **201** when created, **200** otherwise, body `{status, data: ConversationDTO}`. |
| read (`readConversation`), read-state (`setConversationReadState`) | §14.3; respond the conversation DTO. |
| delete conversation | §14.4. |
| conversation labels (`setConversationLabels`) | strict `{labelIds: uuid[] ≤ 100, unique ("Duplicate labels")}`; 404 `Conversation not found`; every id must belong to the session (404 `Label not found in this session`); replace links; bump revision; respond the conversation DTO. |
| labels CRUD | `name` trimmed 1–60, `description` trimmed ≤ 500, `color` `^#[0-9a-fA-F]{6}$` lower-cased; order `name, id`; update/delete 404 `Label not found`; delete bumps the revision of linked conversations and publishes them; every change publishes `AppInvalidation{conversation-labels}` with the session owner; delete responds `{status, data:{labelId}}`. Duplicate names fall through to the generic 409 (TS had no special message). |
| quick messages CRUD | `name` trimmed 1–60; `command` trimmed, lower-cased, 1–40, `^[a-z0-9][a-z0-9_-]*$` ("Use unaccented letters, numbers, hyphens or underscores, without /."); `message` 1–4096 and not blank ("Enter the message."); order `name, id`; duplicate command → 409 "A quick message with this command already exists in this session"; missing → 404 "Quick message not found"; publishes `AppInvalidation{quick-messages}`; delete responds `{status, data:{quickMessageId}}`. |
| contacts | `save` (POST): strict `{name trimmed 1–200, email? (trimmed ≤ 254, valid or ""), annotations? (trimmed ≤ 5000), phoneNumber (≤ 40; remove `+`, spaces, `(`, `)`, `-`; then `^[1-9]\d{6,14}$` "Enter the phone number with country code and area code")}`; `ensureContact`; already saved → 409 "This phone number is already saved in the contacts of this session"; set `is_saved`, `local_name`, `email` (`""` → NULL), `annotations`. `PUT` = `saveExistingContact` (any contact, sets `is_saved`), `PATCH` = `updateContact` (saved only), `DELETE` = unsave (clears `local_name`, `email`, `annotations`); missing → 404 "Contact not found". Every change bumps revisions and publishes the contact and its non-group conversations. |
| contact avatar refresh (`refreshContactAvatar`) | de-duplicate concurrent refreshes per `(session, contact)` with `golang.org/x/sync/singleflight` (§5); the contact must have a non-group conversation with messages (404 "Contact with a conversation not found"); `avatar_checked_at` younger than 1 hour → return as is; the session must be enabled and connected (409 codes); fetch via `GetProfilePictureInfo` for `<phone>@s.whatsapp.net` or the stored JID; no picture or a hidden one (`ErrProfilePictureNotSet`, `ErrProfilePictureUnauthorized`) → `avatar_url` NULL, stored like any other result (§29); any other failure, or a login that ended during the lookup, → 503 `PROFILE_PICTURE_UNAVAILABLE` "Could not update the profile picture"; store `avatar_url` and `avatar_checked_at` after re-checking the contact under the lock. |

Sending, editing and deleting messages from the chat UI are in §15.

### 14.9 Realtime glue

Every write above calls `events.PublishChat(ChatChange{…})` after commit with the same fields TS passes to `publishChatChange`, and `PublishApp` where TS calls `publishAppInvalidation`. Keep a grep checklist in the PR (§10).

### 14.10 Sessions: lifecycle and data cleanup (`internal/sessions`)

Reference: `modules/sessions/*`, `services/whatsapp.ts` (`createSession`, `updateSession`, `archiveSession`, `unArchiveSession`, `removeSession`, `connectSession`, `logoutSession`), `lib/session-deletion.ts`.

**Public session DTO** (TS `publicSession`, an explicit allow-list): `{id, status (null when unknown), disconnectedAt, connectedAt, jid, enabled, userId, profilePictureUrl, displayName, archived, config: {syncFullHistory, markOnlineOnConnect, ignoreGroups, clientConnectionName, rejectCalls, messageOnCall, signatureEnabled, signatureName} | null}`. Never add `device_jid`.

**Validation** (`modules/sessions/schema.ts`): create `{enabled? (default true), displayName? (≤ 100), config: {signatureEnabled (default false), signatureName (trimmed ≤ 100, single line "Use a single line for the signature", default ""), messageOnCall? (≤ 4096), rejectCalls, ignoreGroups, syncFullHistory, markOnlineOnConnect (all default false), clientConnectionName (≤ 100, default "ZappaZ")}}` (non-strict); update is **strict** `{enabled?, displayName?, config?: partial}`; list query `archived` `true|false` (default false), `page`, `pageSize` (strings, §8.4).

| Operation | Rules |
|---|---|
| list | `where id = <scope session>` for session-scoped keys, `user_id = caller` for non-admins, `archived`; order `display_name`, `id`; offset paging; `{status, data, page, pageSize, total}` with `page`/`pageSize` echoed as strings |
| get | 404 `Session not found`; `{…publicSession, qrCodeBase64: engine.QRCodeBase64}` |
| create | caller required (401 "Invalid user"); session-scoped key → 403 "Scoped API keys cannot create sessions"; non-admin with `enabled=false` → 403 "Only administrators can disable sessions"; signature enabled with a blank name → 400 "Enter a name to turn on the signature"; default display name `session_<count of the user's sessions + 1>`; transaction with `session-quota:<userId>` lock: caller blocked or gone → 401 "Access denied"; ≥ `SESSION_QUOTA_PER_USER` sessions (§6.2) → 429 `SESSION_LIMIT_REACHED` "Maximum <n> sessions per user", with the configured number; insert session (`status 'close'`) and config; `engine.Load`, even when the request has ended; publish sessions invalidation; if enabled, `WaitForQR` (≤ 30 s, until the request ends). Response `{…publicSession(stored), status: <runtime status>, qrCodeBase64}` |
| update | non-admin sending `enabled` → 403 "Only administrators can enable or disable sessions"; 400 `Session not found` (TS mapped `SessionNotFoundError` to 400 in this module); signature check against the merged config; update row and config; publish; then, even when the request has ended: not loaded and now enabled → `engine.Load`, `WaitForQR` (only this wait ends with the request), respond with runtime status and QR; loaded and enabled → `engine.Reconfigure`; loaded and disabled → `engine.Unload(Disable)` and status `close`. Response `{…publicSession, qrCodeBase64: engine.QRCodeBase64}` |
| connect | 400 errors from `engine.Connect` (`Session is already connected`, `Session not found`, `Session not enabled`); wait for a running logout (≤ 30 s), then 503 `SESSION_LOGGING_OUT` (§12.7); match the runtime with the row (below); `WaitForQR` (≤ 30 s); `{qrCodeBase64}` |
| logout | no runtime → 400 `Session not found`; `engine.Logout`; `{status:"success", message:"Session logged out: <id>"}` |
| archive | 400 when missing; `engine.Archive`, whose error is returned and leaves the row unarchived; it writes `enabled=false, archived=true` before the runtime goes; match the runtime with the row (below); publish; `{status:"success", message:"Session archived: <id>"}` |
| un-archive | `archived=false` only (stays disabled); publish; `{status:"success", message:"Session un-archived: <id>"}` |
| remove | 400 when missing; `enabled=false, status='close'`, even when the request has ended, so that no connect can start (TS did this after the unload); `engine.Unload(Delete)`; `DeleteSessionData`; `engine.Unload(Delete)` again, for an enable that came in between; after a failure of the first unload or of the data deletion the session stays disabled, unless an enable came in between, and the call can be repeated; after any failure, match the runtime with the row (below); publish with `Deleted: true`; log info `Session removed: <id>`; `{status:"success", message:"Session removed: <id>"}` |

**The runtime follows the row** (`internal/sessions/runtime.go`):

- Updates of one session run one after another, from the read of the row until the runtime is reconfigured or unloaded. The lock is in memory, because there is one process (§30). An update that waits for its turn stops when its request ends, and stores nothing. `engine.Load` and `WaitForQR` run without the lock, so an update does not wait for the dial or the QR code of an enable. A disable does wait for a running dial (§12.7), and the updates behind it wait too.
- An update that fails before the commit changes nothing in the runtime.
- To match the runtime with the row: take the lock; read the row in a new transaction, behind a shared lock on it, because the database can still be working on a commit that failed here; reconfigure, unload or load. The read has 30 s and does not end with the request. For a new session there may be no row to lock yet, so create takes `session-quota:<userId>` instead, which the insert holds.
- After a failed commit (`db.ErrCommit`), create and update do this, publish, and only then answer. When the read fails, for example because the database is restarting, or takes more than 5 s, they repeat it every 500 ms until the 30 s are over. Update returns the error of the commit. So does create, unless the session turns out to be stored and, when enabled, was started: then it answers as usual. If the row cannot be read in time, the error says so and the runtime stays as it is. The update can be repeated.
- It is also done after every `engine.Load`, which can miss a change that comes meanwhile, and at the end of a connect, an archive and a failed remove, which do their own work without the lock. After a load and a failed remove the read is repeated in the same way; a connect and an archive read once. A failure is only logged, because the call has its own result: a session that was loaded runs, and an error would make the caller of a create repeat it. When `engine.Load` itself failed and left no runtime for an enabled row, it is repeated for up to 30 s.
- The end of a connect waits for the lock, also after its request has ended. Behind a disable that is slow to unlink, that can take as long as the disable.
- A disable stops trying to unlink the device 5 s after its request has ended, and then only cleans up here. When the server stops, that logout and each database step of this service that does not end with the request have 5 s left, also while the request is still open (`svc.StopWith`). Otherwise they could use up the 20 s of the shutdown (§8.12). A dial still has only its own limits (§12.16).

**`cleanupSessionData(sessionID, deleteSession bool)`** (TS `session-deletion.ts`), used by `DeleteSessionData` (true) and `ClearSessionMessages` (false, on logout):

1. Transaction (90 s timeout) taking `media-session:<sessionId>` **exclusively**.
2. Storage names = the configured driver's name, every distinct `wa_message_media.storage`, every receipt's `storages`. For each: unknown name → error; otherwise delete everything under the prefix `<encoded sessionId>/` (§16.2; the trailing slash matters for S3 prefixes). Any storage failure → 503 `STORAGE_UNAVAILABLE` "Could not remove all the media of the session. Try again." and **nothing** is deleted from the database, so a retry is possible.
3. Take the session lock.
4. `deleteSession`: delete `webhook_logs` with that `session_id`, the session row (cascades config, contacts, conversations, messages, media, labels, quick messages, webhooks, send history, history batches) and its deletion receipts. The whatsmeow device was already deleted by `engine.Unload(Delete)`.
5. Otherwise: copy the ids of the messages and their media to `wa_message_ids` (§14.3); delete all messages and the stored history batches (§12.10); reset every conversation (`last_message_id`, `last_activity_at`, `last_read_*` NULL, `unread_count 0`, `revision + 1`); delete receipts; after commit publish `{ConversationID, MessagesPruned: true}` for each conversation.

**Send history** (`modules/send-message-history`): `registerSendMessage` inserts `{session_id, recipient_jid, type}` after every API send and publishes `AppInvalidation{usage}` (errors are only logged). Endpoints: `GET /admin/session/{sessionId}/send-message-history` (admin) and `GET /api/v1/session/{sessionId}/send-message-history` (guards in §19). Query: `startDate`, `endDate` (ISO-8601 strings), `granularity` `day|week|month` (default `day`). Defaults are computed **per request** in UTC: start = 30 days ago at 00:00, end = today at 23:59:59.999 (TS computed them once at process start; §29). Invalid dates → 400 `VALIDATION_ERROR` "Start and end date must be valid ISO 8601 dates"; start after end → 400 `BAD_REQUEST` "Start date must be before end date". Rows with `created_at` between start-of-day(start) and end-of-day(end), newest first, bucketed by the start of the period: `day` → `yyyy-MM-dd`; `week` → `<ISO week number>-<calendar year of that week's Monday>` (Luxon `weekNumber`/`year`, kept for parity); `month` → `<month without padding>-<year>`. Response `{total, data: {<bucket>: [{id, sessionId, recipientJid, type, createdAt, updatedAt}]}}`. All date math in UTC.

### 14.11 Tests

Integration tests against a real PostgreSQL (§26.2) for: identity merge (phone + LID merge, conflict when two conversations exist, field precedence), message insert and duplicate with a new `clientRequestId`, edit, revoke, reaction ordering, poll update, final live location, clear chat, history resurrection protection, unread counting and read state, conversation deletion idempotency and storages, each list endpoint's paging (forward, backward, boundaries, invalid and foreign-scope cursors), contact save conflicts, label and quick-message validation messages, session create quota (20) under concurrency, cleanup failure keeping the rows.
## 15. Sending messages

References: TS `services/whatsapp.ts` (`send*Message`, `editTextMessage`, `deleteMessageForEveryone`), `lib/whatsapp-session.ts` (`sendMessage`, `createMediaMessage`, `editTextMessage`, `deleteMessageForEveryOne`, `getRawMessage`, `registerSendMessage`), `lib/message-signature.ts`, `lib/outbound-link-preview.ts`, `lib/utils.ts` (`getMimeTypeFrom*`, `getFileName`, `getLocationFromAddress`), `lib/vcard.ts` (`createVcard`), `modules/whatsapp-messages/*`, `modules/conversation-messages/{send-service,voice-audio,schema}.ts`, and Baileys `Utils/messages.js` (`generateWAMessageContent`, `generateWAMessageFromContent`, `prepareWAMessageMedia`). Baileys built the protobuf for TS. In Go **we** build it, so this section spells out the exact message shapes.

### 15.1 The send pipeline

Code lives in `internal/wa/send.go` (methods on `*Conn`, §12.2), `internal/wa/mediaout.go` (outbound media, §15.7), `internal/waapi` (REST handlers for `/api/v1/session/{id}/message/*`), and `internal/chat/send.go` (chat composer routes). MCP send tools (§20) call the same `waapi` service functions.

```go
type MessageType string // "text" | "image" | "video" | "audio" | "document" | "location" | "contact" (wa_send_message_history.type)

type SendRequest struct {
    To              types.JID          // already resolved by jidutil.CreateJID + types.ParseJID
    Content         *waE2E.Message     // built by §15.3, §15.7, §15.9 (without quote context)
    Type            MessageType
    QuotedID        string             // WhatsApp message id to quote, "" for none
    DelayMS         int                // 0..10000
    Presence        types.ChatPresenceMedia // ChatPresenceMediaText (composing) or ChatPresenceMediaAudio (recording)
    AutoLinkPreview bool               // text only: run §15.3 auto preview
    ClientRequestID string             // chat composer only
}
type SendResult struct {
    Env *normalize.Envelope // the stored/forwarded envelope (Baileys "sent message")
    Ref *chat.StoredRef     // nil when nothing was stored
}
func (c *Conn) Send(ctx context.Context, req SendRequest) (*SendResult, error)
```

`Conn.Send` steps (TS `WhatsappSession.sendMessage`):

1. **Detach from the request.** `ctx = context.WithoutCancel(ctx)` with a timeout of `DelayMS + 120 s`, or `DelayMS + 5 s` from the moment the server stops (§8.12). A client that disconnects mid-send must not leave a message that was sent but not stored. The runtime context still bounds it: if the session is logged out or deleted, the send aborts with 409 `SESSION_NOT_CONNECTED`, or with the 500 of step 5 when WhatsApp can already have the message. When whatsmeow has learned an account only for the other form of a phone number (§12.14), `learnedNumber` takes that number for all steps, and `Envelope.OldNumber` keeps the one of the request.
2. **Delay and typing** (§15.5) when `DelayMS > 0`.
3. **Auto link preview** (§15.3) when `AutoLinkPreview` and the content is text.
4. **Quote** (§15.4) when `QuotedID != ""`.
5. `resp, err := cli.SendMessage(ctx, req.To, msg)`. Error mapping: `whatsmeow.ErrRecipientNotOnWhatsApp` → 400 `RECIPIENT_NOT_ON_WHATSAPP` "The recipient is not on WhatsApp" (whatsmeow asks WhatsApp for the LID of a phone number that it does not know yet, and stops before it sends anything when there is none; not logged, because the error names the number); generation changed, `whatsmeow.ErrNotConnected`, `ErrNotLoggedIn` or `ErrClientIsNil` → 409 `SESSION_NOT_CONNECTED` "Session is disconnected", but only while the message has not left (`resp.DebugTimings.Send` and `Retry`), because the web chat lets a person repeat a request that got a 4xx; anything else → 500 (cause logged with `sessionId` and type; the body is the generic 500 of §8, or a text that says that the message may have arrived, when it has left). TS let Baileys errors become 500 too.
   - **Other form of the number**: before the 400, a number that has one (`jidutil.OtherForm`, §12.14) gives one more question. `knownNumber` asks `cli.IsOnWhatsApp` for both forms, and the message goes to the other one when it has the account. Steps 4, 6, 7 and 9 then use that number, and `Envelope.OldNumber` keeps the JID of the request for the store (§14.1). When WhatsApp names another account for the number of the request, that number stays. A failed question is mapped like a failed send.
6. **Envelope** (§12.8, "our own sends"): `Key{RemoteJID: req.To.String(), FromMe: true, ID: resp.ID}`, `Message = msg` (final, with quote and preview), `MessageTimestamp = resp.Timestamp.Unix()`, `Status = PENDING (1)`. For groups and `status@broadcast`, also set `Info.Participant = own phone JID` (Baileys `participant: userJid`). For a LID recipient, resolve `RemoteJIDAlt` with `cli.Store.LIDs.GetPNForLID` (and for a phone recipient, `GetLIDForPN`), like the live pipeline (TS `resolveMessagePhone`); lookup errors are ignored.
7. **Store**: `ref, err := sink.StoreMessage(ctx, sessionID, env, events.SourceSend, ownJID, req.ClientRequestID)`. An identity conflict is logged (warn) and gives `ref = nil`. Any other error is logged as `Sent message could not be stored` (error) and also gives `ref = nil`: the message **was** sent, so API callers still get success and do not retry into a duplicate (TS returned 500 here; §29). The chat composer turns a missing row into its own 500 (§15.8).
8. **Forward** `messages.send` with `{message: webhookMessage(normalizeWithThumbnails(env), ref)}` (§13.12, §17.6).
9. **Send history**: insert `wa_send_message_history{session_id, recipient_jid: req.To.String(), type}` and publish `AppInvalidation{Resource: usage, SessionID, OwnerID}`. Errors are logged as warn `Error registering message.send event, sessionId: <id>` and never fail the send.
10. Return `{Env: env, Ref: ref}`.

Every path that goes through `Conn.Send` (API sends, chat composer sends, MCP sends, the `messageOnCall` auto-reply of §12.12) stores the message, forwards `messages.send` and counts in send history. **Edits and deletes do not** (§15.6): TS sent them with `client.sendMessage` directly, with Baileys `emitOwnEvents: false`, so they never produced a stored row, a `messages.send` event or a history row. Keep that.

There is no per-session send serialization (TS had none; whatsmeow is safe for concurrent sends). The HTTP rate limiter (§8.6) and the outbound and media semaphores (§16.8, §18) bound the load.

### 15.2 Recipients and request validation (API routes)

All API send routes are `POST /api/v1/session/{sessionId}/message/{text|image|video|audio|document|contact|location}` with the `sessionMiddlewares` stack (§19). Bodies are JSON and validated with the zod-like issue format of §8.4. Copy the field rules from `modules/whatsapp-messages/schema.ts`:

| Schema | Fields |
|---|---|
| Base (all) | `number` string 1..128 (required); `mentions?` array ≤ 100 of strings ≤ 128; `quoted?` string ≤ 128; `delay?` integer 0..10000 |
| Text | Base + `signMessage?` bool; `signatureName?` (trim, then 1..100, single line: regex `^[^\r\n]*$`, message `Use a single line for the signature`); `message` string 1..65536; `linkPreview` bool, default `true` |
| Image, Document | Base + `source` (MediaSource, §18.4); `fileName?` ≤ 255; `caption?` ≤ 4096 |
| Video | Image + `gifPlayback` bool, default `false` |
| Audio | Base + `source`; `caption?` ≤ 4096 (accepted and ignored: `AudioMessage` has no caption); `asVoiceNote` bool, default `false` |
| Contact | Base + `contact{firstName, lastName, phoneNumber, displayName?, organization?, url?, email?}` (all strings) |
| Location | Base + `location{degreesLatitude?, degreesLongitude?, name?, address?, url?, comment?}` (numbers / strings) |

These schemas are **not strict** (unknown keys are ignored), unlike the chat schemas. Recipient resolution: `jid := jidutil.CreateJID(number)`, then `types.ParseJID(jid)`; a parse failure → 400 `BAD_REQUEST` "Invalid JID". Mentions go through `chat.ResolveMentions`: `jidutil.CreateJID`, and then `jidutil.PrivateIdentifier` unless it is the JID of a bot (`<digits>@bot`). Only a person or a bot can be mentioned: anything else, such as a group or `abc`, gives the same 400. Every route sends them (§15.3), and so does an edit (§15.6).

**Error mapping** (TS `executeWhatsappMessage`): session missing from the engine → 404 `SESSION_NOT_FOUND` "Session not found"; invalid media, JID, location, session or access-denied errors → 400 `BAD_REQUEST` with the original message; everything else propagates. Captions equal to `null`, `"null"` or `"undefined"` become `""` (TS `normalizeCaption`); an empty caption is not set on the proto.

### 15.3 Text, signature, mentions and link previews

**Signature** (`chat.SignText(text, cfg, signMessage *bool, signatureName *string) (string, error)`, TS `signTextMessage`):

```
enabled := signMessage ?? cfg.SignatureEnabled          // pointer nil → session default
if !enabled { return text }
name := jsutil.Trim(signatureName ?? cfg.SignatureName)   // JS trim(), §13.1
if name == "" { 400 SIGNATURE_NAME_REQUIRED "Enter a name to sign the message" }
return "*" + name + ":*\n" + text
```

Only text sends are signed: the API text route and the chat text route. Media captions, edits and the `messageOnCall` reply are never signed (TS).

**Text content** (Baileys always used `extendedTextMessage`, never `conversation`):

```go
msg := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text)}}
if len(mentionJIDs) > 0 {
    msg.ExtendedTextMessage.ContextInfo = &waE2E.ContextInfo{MentionedJID: mentionJIDs} // []string of JID strings
}
```

**Mentions.** The other kinds carry them in the `ContextInfo` of their own content message, built by the same `wa.MentionContext(jids)`: `MediaInput.Mentions` for media (§15.7), and `ContactMessage` and `LocationMessage` directly. Without mentions the field stays unset. The server does not write or check the `@number` in the text or caption; WhatsApp highlights a mention only where the text has it. TS checked the mentions of these kinds and then dropped them (§29.4).

API text: `AutoLinkPreview = linkPreview` (TS passed `linkPreview: undefined` when true, so `sendMessage` computed the safe preview, and `null` when false). Chat text: always `AutoLinkPreview = true` (TS `linkPreview: undefined`). `messageOnCall`: `true` (it goes through the same `sendMessage`).

**Auto link preview** (`outbound.LinkPreview(ctx, url) *Preview`, TS `outboundLinkPreview`):

1. `url` = the first match of `(?i)https?://[^\s]+` in the text (JS `\s` = the Unicode whitespace class of §13.1). No match → no preview.
2. GET it through the SSRF client (§18) with a 1 MiB body limit and the usual 15 s deadline. Any error, non-2xx status (redirects are not followed) or a body over 1 MiB → no preview, logged at debug as `Link preview unavailable or destination refused`. **Never fetch images** (no thumbnail, `JPEGThumbnail` stays empty).
3. Port link-preview-js `parseResponse` (v5.0.1, `build/shared.js`), only the parts used: take the `Content-Type` header up to the first `;`. If it matches `image/`, `audio/`, `video/` or `application/` (case-insensitive) → no preview. If it is missing, `text/*` or anything else → parse as HTML with `golang.org/x/net/html` (body bytes read as UTF-8):
   - `title` = `content` of the first `<meta property="og:title">`, else of the first `<meta name="og:title">`, else the concatenated text of `<title>` elements that are direct children of `<head>` (cheerio `head > title` `.text()`, untrimmed). Empty strings count as missing for the `||` chain.
   - `description` = first non-empty `content` of `<meta name="description">`, `<meta name="Description">`, `<meta property="og:description">` (attribute values compared exactly, case-sensitive, like the CSS selectors).
4. Result: `{MatchedText: url, Title: jsutil.TruncateUTF16(title, 512), Description: jsutil.TruncateUTF16(description, 2048) or unset when missing}` (`jsutil.TruncateUTF16`, §13.1). The title may be the empty string (parity).
5. Apply to the text message like Baileys: `MatchedText = url`, `Title = title`, `Description = description` (when set), `PreviewType = ExtendedTextMessage_NONE` (0). Do not set `CanonicalURL` (Baileys did not copy `canonical-url` into the message).

### 15.4 Quoting a message

Resolution (TS `getRawMessage`): `env, err := sink.FindRawMessage(ctx, sessionID, req.QuotedID, req.To.String())`.
- `AMBIGUOUS_MESSAGE_ID` (409) propagates (TS rethrew it).
- Any other error is logged as warn `Error retrieving message from the database` and the message is sent **without** a quote. Not found → sent without a quote, silently.

Building the context (port of Baileys `generateWAMessageFromContent`, `quoted` branch), in `internal/wa/quote.go`:

1. `participant` = own phone JID when `env.Key.FromMe`; otherwise the first non-empty of `env.Info.Participant`, `env.Key.Participant`, `env.Key.RemoteJID`. Then `jidutil.NormalizedUser(participant)`.
2. `quoted := normalize.NormalizeContent(env.Info.Message)` (the §13.3 unwrap loop). Pick its **content field**: the single populated field of `waE2E.Message` other than `messageContextInfo` and `senderKeyDistributionMessage` (if several are set, the lowest field number). Build a new `waE2E.Message` holding a `proto.Clone` of only that field, and clear the clone's `contextInfo` field when the content type has one (use `protoreflect` to find a field named `contextInfo`). No content field → send without a quote.
3. On the outgoing content sub-message (the `ExtendedTextMessage`, `ImageMessage`, …; again found with `protoreflect`), take its existing `ContextInfo` (keeping `MentionedJID`) or a new one, and set `Participant = participant`, `StanzaID = env.Key.ID`, `QuotedMessage = quoted`, and `RemoteJID = env.Key.RemoteJID` **only** when it differs from `req.To.String()`.

API routes: only the **text** route quotes (TS passed `quoted` only for text; media, contact and location ignored it). Chat composer: text and media both quote (§15.8).

### 15.5 Delay and typing

When `DelayMS > 0` (TS order and timings):

1. `cli.SubscribePresence(ctx, to)`
2. sleep 500 ms
3. `cli.SendChatPresence(ctx, to, types.ChatPresenceComposing, req.Presence)`: media `ChatPresenceMediaAudio` shows "recording" (API audio sends), otherwise "typing"
4. sleep `DelayMS`
5. `cli.SendChatPresence(ctx, to, types.ChatPresencePaused, types.ChatPresenceMediaText)`

Sleeps use `select` on `ctx.Done()`. Presence errors are logged at debug and do not fail the send (a typing indicator must not block a message; TS let them throw, §29). `delay` exists only on API routes and on `messageOnCall` (1000 ms, §12.12).

### 15.6 Editing and deleting

**Edit, shared rules** (`chat.EditMessage(ctx, sessionID, conversationID, recordID, edit)`, TS `edit-service.ts#editTextMessage`). The body schema is `EditMessageSchema` (strict object): `text` string, min 1 (`Enter the message text`), max 65536 (`Use at most 65,536 characters`), and not blank after trim (`Enter the message text`); `mentions?` array ≤ 100 of strings ≤ 128, checked and turned into JIDs as in a send (§15.2; §29.7, entry 79). Route body limit: 512 KiB.

1. Load the message with its conversation and media by `(session_id, conversation_id, id)`; missing → 404 `MESSAGE_NOT_FOUND` "Message not found".
2. `!from_me` → 403 `FORBIDDEN` "Only your own messages can be edited".
3. `dto := MessageDTO(row)`; `type != "text"`, `deleted_at != NULL` or `dto.Interactive != nil` → 409 `MESSAGE_NOT_EDITABLE` "Only existing text messages and text replies can be edited".
4. Session not enabled → 409 `SESSION_NOT_ENABLED` "Session is disabled"; not connected → 409 `SESSION_NOT_CONNECTED` "Session is disconnected".
5. `mentions` sent → they replace the stored ones, and an empty list removes all. Not sent → the stored ones (`dto.Mentions`) stay, except those whose `@number` is in `row.text` and not in the new text; the number can be the one of the JID or the one that `CreateJID` turns into it. `row.text == text` and the same mentions, in any order → return `dto` unchanged (no WhatsApp call).
6. `key := {ID: row.message_id, RemoteJID: conversation.jid, FromMe: true}`.
7. `newContent, err := conn.EditText(ctx, key, text, mentions)`:
   - `FindRawMessage(sessionID, key.ID, key.RemoteJID)`; not found → error.
   - Build `&waE2E.Message{ExtendedTextMessage: {Text, ContextInfo: {MentionedJID}}}` (no `ContextInfo` without mentions) and apply the auto link preview (§15.3). TS left this to Baileys' unrestricted fetcher; Go uses the SSRF-safe one (§29).
   - `cli.SendMessage(ctx, chatJID, cli.BuildEdit(chatJID, key.ID, newContent))`. whatsmeow wraps it in `editedMessage.message.protocolMessage{type: MESSAGE_EDIT, key, editedMessage, timestampMs}` and sets the `edit="1"` stanza attribute.
   - Any error (including not found) → 502 `MESSAGE_EDIT_FAILED` "WhatsApp edit could not be confirmed; do not retry automatically" (cause logged).
8. `sink.UpdateMessage(ctx, sessionID, key, chat.MessageUpdate{Message: newContent}, ownJID)` (§14.2 edit branch).
9. Reload the row; missing → 404 "Message not found"; return its DTO.

From step 7 on, the edit goes on when the request ends, as in TS. Otherwise WhatsApp could show an edit that the stored message does not have. A logout or a stop of the engine still cancels the send, and so does the stop of the server after 5 s (§8.12).

Routes:
- Chat: `PATCH /api/v1/session/{sessionId}/conversations/{conversationId}/messages/{messageRecordId}` (guards: rate limit, session, session auth; body limit 512 KiB) → 200 `{status:"success", data: MessageDTO}`.
- API: `PATCH /api/v1/session/{sessionId}/message/{messageId}` (WhatsApp id) → `FindLegacyMessage(sessionID, messageId)` (the row-level lookup behind `FindRawMessage`; two matches → 409 `AMBIGUOUS_MESSAGE_ID` "AMBIGUOUS_MESSAGE_ID: specify the conversation"; none → 404 "Message not found"), then the shared rules with its `conversation_id` and record id → 200 `{status:"success", data: MessageDTO}`.

**Reaction, API** (`PUT /api/v1/session/{sessionId}/message/{messageId}/reaction`, strict `{emoji}`; TS had none, §29.7 entry 94). `chat.Store.ReactToMessage`, which `send_reaction` (§20.3) shares:

1. `emoji` is empty, which removes the reaction, or exactly one emoji. The check knows the blocks of the emoji and their joiners, skin tones and flags, not each emoji → 400 with an issue for `emoji`.
2. Find the message as the edit does. A deleted message, a notice of the chat, a chat that is not listed by its type, or a group message without an author → 409 `CONFLICT` "WhatsApp does not take a reaction to this message". Then the session must be enabled and connected.
3. Send `reactionMessage` with the key of the message. In a group the key has the author in the form of the stored envelope. In the announcement group of a community → 409 `CONFLICT` "Zappaz cannot react in the announcement group of a community", because WhatsApp takes only encrypted reactions there. Any other error → 502 `INTERNAL_SERVER_ERROR` "WhatsApp reaction could not be confirmed".
4. Store the reaction in place of the last one of the account, which can be under its other JID form, also when both have the same second, but not in place of a later one. Send `messages.reaction` to the webhooks (§17.6) and the live event of the message.
5. Respond 200 `{status:"success", data: MessageDTO}`.

**Delete for everyone, API** (`DELETE /api/v1/session/{sessionId}/message/{messageId}`, TS `deleteMessageForEveryOne(id)`):

1. `env, err := sink.FindRawMessage(ctx, sessionID, messageId, "")`. Not found, ambiguous or any error → warn `Could not delete message <id> because it was not found` → respond 200 `{status:"success", deleted:null}`. (Parity: TS caught every error here.)
2. `revoke := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: REVOKE, Key: &waCommon.MessageKey{RemoteJID, FromMe, ID, Participant (only when non-empty)}}}` from the stored key (this also allows a group admin to revoke someone else's message, as TS did). Send it to `RemoteJID`. Any error → the same warn and `deleted:null`.
3. Success → `sink.UpdateMessage(ctx, sessionID, storedKey, chat.MessageUpdate{Deleted: true}, "")` so the chat shows the tombstone. TS skipped this because of `emitOwnEvents: false`, which left a deleted message visible in its own UI (§29). Update errors are logged, not returned.
4. Respond 200 `{status:"success", deleted: <SendResponseJSON of the revoke envelope, §15.10>}`.

`chat.APIDeleteResult` also carries the reason (`Err`) whenever `deleted` is null. HTTP does not send it; the MCP tool `delete_message` returns it as its error (§20.3, §29): 404 `MESSAGE_NOT_FOUND` "Message not found" (also for a row whose key a cleared chat removed), 409 `AMBIGUOUS_MESSAGE_ID`, 502 `INTERNAL_SERVER_ERROR` "WhatsApp deletion could not be confirmed" for a failed revoke, and any other lookup error as it is.

**Delete for everyone, chat** (`DELETE /api/v1/session/{sessionId}/conversations/{conversationId}/messages/{messageRecordId}`, TS `deleteChatMessage`):

1. The conversation must be a listed chat (404 `CONVERSATION_NOT_FOUND` "Conversation not found"); session enabled and connected (the two 409s above).
2. Load the message (404 "Message not found"); `!fromMe` → 403 `FORBIDDEN` "Only your own messages can be deleted for everyone"; already deleted → return its DTO.
3. `key := {ID: messageId, RemoteJID: conversation.jid, FromMe: true}`; send the revoke built from it. Any error → 502 `INTERNAL_SERVER_ERROR` "WhatsApp deletion could not be confirmed".
4. `UpdateMessage(key, Deleted)`; return 200 `{status:"success", data: MessageDTO}`.

In both ways to delete, the revoke and the update of the row go on when the request ends, as in an edit. Otherwise the message could be gone on WhatsApp and stay in the chat. A logout or a stop of the engine still cancels the send, and so does the stop of the server after 5 s (§8.12).

### 15.7 Outbound media (API sends from URL or base64)

**Source decoding** (`outbound.DecodeMediaSource(ctx, source, fileName) (data []byte, mimeType string, err error)`, TS `createMediaMessage` + `getMimeTypeFrom*`). The request schema already guaranteed "base64 within the size limit, or a permitted URL" (§18.4).

- **URL** (`validator.isURL` with `require_protocol`, i.e. it starts with `http://` or `https://` and parses): GET through the SSRF client with `maxBytes = MediaMaxFileSizeBytes`.
  - 404 → 400 `BAD_REQUEST` "Could not fetch file from URL".
  - Body over the limit → 413 `PAYLOAD_TOO_LARGE` "File exceeds N MiB" (TS logged it and answered the generic 400 below; §29).
  - Other failures → warn `Error fetching file from URL` (source `getMimeTypeFromUrl`) and 400 "Could not determine mimetype from the provided source".
  - MIME = the `Content-Type` header via `mime.ParseMediaType`: the lowercased media type, keeping a `codecs` parameter for `audio/*` (`audio/ogg; codecs=opus` is what WhatsApp expects for voice notes). If the header is missing, unparsable or `application/octet-stream`, fall back to sniffing (§16.3). If that also gives `application/octet-stream`, use the file-name extension. Still nothing → 400 "Could not determine mimetype from the provided source". (TS used the raw header and nothing else; §29.)
- **Base64**: strip the prefix `^data:.*;base64,`; decoded length over `MediaMaxFileSizeBytes` → 413 `PAYLOAD_TOO_LARGE` "File exceeds N MiB"; decode with `base64.StdEncoding` (invalid → 400 "Invalid media source, must be a URL or base64 string"). MIME = sniffed type (§16.3), with `; codecs=opus` for an Ogg file whose first packet is `OpusHead`, unless it is `application/octet-stream`, then the extension of `fileName` (`mime.TypeByExtension` is OS-dependent: use `mimetype`'s extension table through a small fixed map in `internal/media/mimeext.go`). Nothing found → 400 "Could not determine mimetype from the provided source" (TS threw a plain `Error`, which became a 500).
- Neither → 400 "Invalid media source, must be a URL or base64 string".

**File name** (TS `getFileName`, with its bug fixed): `name := fileName or "file"`. When `name` contains a `.` after its first character, drop the last extension. Append `"." + ext`, where `ext = strings.TrimPrefix(mimetype.Lookup(mimeType).Extension(), ".")`, or `bin` when the type is unknown or has no extension. So `report.final.pdf` + `application/pdf` → `report.final.pdf`, and `file` + `image/jpeg` → `file.jpg`. TS produced `.jpeg` for `file` (the bug), and used the `mime` npm extensions (`jpeg`, `mpga`); Go uses `mimetype`'s (`jpg`, `mp3`) (§29). Only `DocumentMessage` carries a file name.

**Building the message** (`wa.BuildMedia(ctx, cli, in MediaInput) (*waE2E.Message, error)`, port of Baileys `prepareWAMessageMedia`):

```go
type MediaInput struct {
    Kind        string // image | video | audio | document
    Data        []byte
    Mimetype    string
    Caption     string // set only when non-empty; ignored for audio
    Mentions    []string // JIDs, for ContextInfo; unset when there are none
    FileName    string // document only
    GifPlayback bool   // video only
    PTT         bool   // audio only
}
```

1. Run concurrently (`errgroup`):
   - **Upload**: `up, err := cli.Upload(ctx, in.Data, mediaType)` with `whatsmeow.MediaImage|MediaVideo|MediaAudio|MediaDocument`. Errors → 500 (cause logged as `Media upload failed`).
   - **Extras**, best effort: failures are logged at warn as `Failed to obtain media metadata` and never fail the send. Skip them when the media-processing semaphore (§16.8) is full.
     - image → decode (`image/jpeg`, `image/png`, `image/gif`, `golang.org/x/image/webp`); `DecodeConfig` first and skip images over 25,000,000 pixels; resize to **32 px wide**, height `max(1, round(h × 32 / w))`, with `x/image/draw.ApproxBiLinear`; encode JPEG quality 50 → `JPEGThumbnail`; `Width`/`Height` = original dimensions (Baileys + sharp).
     - video → first frame through ffmpeg (§16.6): `-ss 0 -i <tmpfile> -vf scale=32:-1 -frames:v 1 -f image2 -c:v mjpeg pipe:1` → `JPEGThumbnail` (Baileys `extractVideoThumb`).
     - audio → `Seconds = floor(duration)` from ffprobe (§16.6) (Baileys used `music-metadata`). No waveform: TS had no `audio-decode`, so Baileys never produced one.
2. Fill the common fields from `up`: `URL`, `DirectPath`, `MediaKey`, `FileEncSHA256`, `FileSHA256`, `FileLength`, plus `MediaKeyTimestamp = now (unix s)` and `Mimetype`.
3. Per kind:
   - `ImageMessage{…common, Caption?, JPEGThumbnail?, Width?, Height?}`
   - `VideoMessage{…common, Caption?, GifPlayback: proto.Bool(in.GifPlayback), JPEGThumbnail?}`
   - `AudioMessage{…common, PTT: proto.Bool(in.PTT), Seconds?}`
   - `DocumentMessage{…common, Caption?, FileName}`

API routes (TS `send{Image,Video,Audio,Document}Message`): no `quoted`; `mentions` are sent (TS dropped them for media, §29.4); `delay` is honoured; `Presence` = recording for audio, composing otherwise; `Type` = the route kind.
- Image: `{Kind: image, Caption}`.
- Video: `{Kind: video, Caption, GifPlayback}`.
- Audio: `{Kind: audio, PTT: asVoiceNote}`. The bytes are sent as given, with no transcoding (TS parity; WhatsApp only renders voice notes for `audio/ogg; codecs=opus`, which is documented in the OpenAPI description, §21).
- Document: `{Kind: document, Caption, FileName: getFileName(fileName, mime)}`.

### 15.8 Chat composer sends (text and multipart media)

**Send context** (TS `sendContext`), shared by text and media:
1. The conversation `(session_id, id)` must be a listed chat, else 404 `CONVERSATION_NOT_FOUND` "Conversation not found".
2. The session must be enabled (409 `SESSION_NOT_ENABLED` "Session is disabled") and connected (409 `SESSION_NOT_CONNECTED` "Session is disconnected").
3. With `replyToMessageRecordId`: the message `(session_id, conversation_id, id, deleted_at IS NULL)` must exist, else 404 "Quoted message not found"; `QuotedID = its message_id`.
4. Result: `{jid: conversation.jid, quotedID}`.

**Send** (TS `send`): `Conn.Send(SendRequest{To: jid, Content, Type: kind, QuotedID, AutoLinkPreview: kind == text, ClientRequestID})`. Then:
- `result.Env.Key.ID == ""` → 500 `INTERNAL_SERVER_ERROR` "Send result is uncertain; do not retry automatically" (defensive; whatsmeow always returns an id).
- `FindLegacyMessage(sessionID, id, jid)` finds nothing → 500 `INTERNAL_SERVER_ERROR` "Sent message could not be confirmed in storage".
- Return 201 `{status:"success", data: MessageDTO}` via the chat read service (§14.7). The message is read from the chat that stored it, so `conversationId` differs from the one of the path when each form of the number has a chat (§14.1). The web app then offers to open that chat.
- A 4xx means that nothing was sent. The web app then shows the reason and lets the person send again; after a 5xx, a timeout or no answer it shows the message as uncertain and never repeats it. So no 4xx may follow a message that can have left (§15.1 step 5).

**Text route** `POST /api/v1/session/{sessionId}/conversations/{conversationId}/messages/text`. Body limit 32,768 bytes (413 `PAYLOAD_TOO_LARGE` "Request body is too large"). Body `SendTextSchema` (strict):
- the signature fields of §15.2;
- `text` 1..4096, not blank (`Text cannot be blank`);
- `replyToMessageRecordId` uuid, nullable/optional;
- `clientRequestId` uuid, required.

The text is signed (§15.3).

**Media route** `POST …/conversations/{conversationId}/messages/media`, `multipart/form-data`. Body limit `MediaMultipartBodyBytes` (413 `PAYLOAD_TOO_LARGE` "Upload body is too large"). Parse with `r.MultipartReader()` and stream the file part to a temp file, so memory use stays low. `ParseMultipartForm` with a 1 MiB memory cap is acceptable when temp files are cleaned up. Fields (`SendMediaSchema`, strict: any other field → the zod-like `unrecognized_keys` issue):
- `file` (required, a file part);
- `kind` `image|video|audio|document`;
- `caption?` ≤ 4096;
- `voice` `"true"|"false"` (default `"false"`);
- `replyToMessageRecordId?` uuid;
- `clientRequestId` uuid.

Refinement: `voice == "true"` requires `kind == "audio"`, message `voice is only valid for audio`.

Processing (TS `sendChatMedia`), in order:
1. Size > `MediaMaxFileSizeBytes` → 413 `PAYLOAD_TOO_LARGE` "File exceeds N MiB". Size 0 → 415 `UNSUPPORTED_MEDIA_TYPE` "File is empty".
2. Sniff (§16.3); unknown → `application/octet-stream`.
3. `browserAudio := voice && kind == audio && (mime == "video/webm" || mime == "video/mp4")`. If `kind != document`, `!strings.HasPrefix(mime, kind+"/")` and `!browserAudio` → 415 `UNSUPPORTED_MEDIA_TYPE` "File bytes do not match media kind".
4. Voice → `media.EncodeVoice(ctx, data)` (below); `mime = "audio/mpeg"`.
5. `fileName` = the part's file name after the last `/` or `\`, cut to 200 UTF-16 units, or `file` when empty.
6. Content via `BuildMedia`:
   - image/video: `{Caption}`;
   - audio: `{PTT: false}`. The MP3 is sent as regular audio, not a voice note: this is deliberate in TS, because browsers record webm/mp4;
   - document: `{FileName: fileName, Caption}`.
   Then **Send** as above (quotes allowed).

**Voice encoding** (`media.EncodeVoice`, TS `encodeVoiceAudio`):
- Acquire the media-processing semaphore without waiting (full → 429 `RATE_LIMITED` "Resource capacity exceeded; retry later").
- `exec.CommandContext` with `ffmpeg -hide_banner -loglevel error -nostdin -protocol_whitelist pipe -i pipe:0 -map 0:a:0 -vn -ac 1 -ar 48000 -c:a libmp3lame -b:a 128k -f mp3 pipe:1`. Feed stdin from the input; discard stderr. A 30 s timer kills the process (`cmd.Cancel` = SIGKILL, `WaitDelay` 5 s).
- Output is read through a counter: more than `MediaMaxFileSizeBytes` → kill → 413 `PAYLOAD_TOO_LARGE` "Encoded voice note exceeds N MiB".
- `exec.ErrNotFound` (or a start failure) → 503 `INTERNAL_SERVER_ERROR` "Voice recording requires FFmpeg on the server".
- Timeout → 415 `UNSUPPORTED_MEDIA_TYPE` "Audio encoding timed out". Non-zero exit or empty output → 415 "Could not decode the audio recording".

### 15.9 Location and contact

**Location** (TS `sendLocationMessage`):
- Port the falsy check exactly: if `!(lat != nil && *lat != 0 || lon != nil && *lon != 0)`, then an empty `address` → 400 `BAD_REQUEST` "At least one of address or coordinates is required". Otherwise geocode: `outbound.Geocode(ctx, address)`.
- Geocoding GETs `https://nominatim.openstreetmap.org/search?format=json&q=<address trimmed, with every "," removed>` through the SSRF client with `User-Agent: zappaz/<version>` (Nominatim requires an identifying agent; **never** add an operator email or any personal data) and `Accept-Language: pt-BR`. It takes the first result and sets `lat`/`lon` with `strconv.ParseFloat` on its `lat`/`lon` strings.
- No result or any error → warn `Error fetching location from address` and send without coordinates (TS parity).
- Content: `&waE2E.Message{LocationMessage: {DegreesLatitude?, DegreesLongitude?, Name?, Address?, URL?, Comment?}}` (unset when absent). `Type = location`, `delay` honoured.

**Contact** (TS `sendContactMessage` + `createVcard`):
- `wuid := jidutil.CreateJID(contact.phoneNumber)`; `waid` = the digits when `wuid` matches `^(\d+)@s\.whatsapp\.net$`, else 400 `BAD_REQUEST` "Contact must have a phone-number WhatsApp JID".
- A `url` containing `\r` or `\n` → 400 "Contact URL must not contain line breaks".
- `escape(v)` replaces, in this order, `\` → `\\`, (`\r\n`|`\r`|`\n`) → `\n` (the two characters), `;` → `\;`, `,` → `\,`.
- `displayName := contact.displayName ?? firstName + " " + lastName` (nil check: an empty string is kept).
- vCard (LF line endings, exact):

```
BEGIN:VCARD
VERSION:3.0
N:<escape(lastName)>;<escape(firstName)>;;;
FN:<escape(displayName)>
ORG:<escape(organization)>;          ← only when organization is non-empty
EMAIL:<escape(email)>                ← only when email is non-empty
URL:<url>                            ← only when url is non-empty (not escaped)
TEL;type=CELL;type=VOICE;waid=<waid>:+<waid>
END:VCARD
```

- Content: `&waE2E.Message{ContactMessage: {DisplayName: displayName, Vcard: vcard}}`. Baileys dropped `displayName` for a single contact; setting it is harmless and improves the preview (§29). `Type = contact`, `delay` honoured.

### 15.10 Response shapes

API send routes and MCP send tools return 200 `{status:"success", message: SendResponseJSON(env)}`. `SendResponseJSON` reproduces the JSON of a Baileys `WebMessageInfo` (protobufjs `toJSON`: int64 as strings, enums as names, bytes as base64, unset fields omitted):

```json
{"key":{"remoteJid":"5511999999999@s.whatsapp.net","fromMe":true,"id":"3EB0…"},
 "message":{"extendedTextMessage":{"text":"Olá"}},
 "messageTimestamp":"1764633600",
 "participant":"<own jid, groups and status only>",
 "status":"PENDING"}
```

- `key`, `messageTimestamp`, `participant` and `status` are written by hand in exactly this form.
- `message` = `protojson.MarshalOptions{UseProtoNames: false, EmitUnpopulated: false}` of `waE2E.Message`, decoded to `map[string]any` and with every key renamed by `normalize.BaileysJSONName`. whatsmeow renamed fields that Baileys keeps in plain camel case (`URL` → `url`, `JPEGThumbnail` → `jpegThumbnail`, `fileSHA256` → `fileSha256`, `stanzaID` → `stanzaId`, `remoteJID` → `remoteJid`, `PTT` → `ptt`).
- The rule: a leading run of capitals becomes lower case, except that its last capital starts the next word when a lower-case letter follows (`JPEGThumbnail` → `jpegThumbnail`). Any later run of capitals and digits becomes Title case (`SHA256` → `Sha256`, `ID` → `Id`).
- Checked against Baileys' `WAProto.proto` for every field reachable from `WebMessageInfo`, this rule matches 1,532 of 1,553 compared names. The known exceptions go in an explicit map: `faviconMMSMetadata`, `thumbnailCdnUrl`, `profilePhotoCdnUrl`, `faviconCdnUrl`, `keyIds`, `imageUrls`, `messageC2STimestamp`.
- Add a reference test (build tag `reference`) that parses `$ZAPPAZ_TS_REF/node_modules/baileys/WAProto/WAProto.proto`. It compares names by (message name, field number) wherever the message name is unique in both schemas, so new exceptions are caught when whatsmeow is upgraded.

Other shapes:
- API delete: `{status:"success", deleted: SendResponseJSON | null}`.
- API edit: `{status:"success", data: MessageDTO}`.
- Chat sends: 201 `{status:"success", data: MessageDTO}`.
- Chat edit and delete: 200 `{status:"success", data: MessageDTO}`.

### 15.11 Tests

- `SignText`: default on/off, per-request override both ways, blank name → 400, whitespace trimming, single-line rule in the schema.
- Auto link preview: `httptest` server pages with `og:title`, `<title>` only, `name="og:title"`, description order, `image/png` (no preview), `application/json` (no preview), missing content type (parsed), 1 MiB + 1 body (no preview), redirect (no preview), UTF-16 truncation at 512 / 2048 with an emoji at the boundary. (The SSRF client needs a test hook that allows loopback, §18.6.)
- Quote builder: quoted from me vs. from others (participant precedence), group (`remoteJid` set only when different), ephemeral/view-once-wrapped quoted content, `contextInfo` stripped from the quoted copy, mentions preserved, missing content field.
- `BuildMedia` with a fake uploader interface (`Upload(ctx, []byte, whatsmeow.MediaType) (whatsmeow.UploadResponse, error)`), so tests do not need a live client: image thumbnail is 32 px wide JPEG with original dimensions; video thumbnail via ffmpeg (skipped when ffmpeg is absent, `t.Skip`); audio seconds via ffprobe; caption omitted when empty; `GifPlayback` and `PTT` set.
- Mentions: for all seven kinds, over REST and MCP, in the content that is sent, the answer, the webhook and the stored message; no `ContextInfo` without them; an invalid one stops the send before the media is loaded.
- `DecodeMediaSource`: data-URL prefix, invalid base64, oversize base64 (413), URL 404, URL oversize (413), header with parameters, octet-stream fallback to sniffing then extension, no MIME → 400.
- `getFileName` table: `file`/`image/jpeg` → `file.jpg`, `a.b.pdf`, `.env`, unknown type → `.bin`.
- vCard builder: escaping of each special character, optional lines, the exact output for the TS test fixtures (copy `test/**/vcard*.test.ts` cases).
- Location: falsy-coordinate rule (0 counts as missing), geocode success, empty result, error (fake Nominatim through the SSRF test hook).
- `EncodeVoice`: a tiny webm/opus fixture (generated with ffmpeg in the test and skipped without it) → MP3 output; garbage input → 415; oversize output (set a tiny limit) → 413; missing binary (`PATH` empty) → 503.
- Chat media validation: kind/MIME mismatch, browser webm voice accepted, `voice` with `image` → validation error, empty file → 415, unknown multipart field → validation error.
- Edit/delete: every status code path in §15.6 with a fake `Conn`; API delete returns `deleted:null` on not found and ambiguous ids; successful API delete tombstones the row.
- `Conn.Send` with a fake client: store failure still succeeds for API callers; `messages.send` forwarded with a nil ref; send-history insert failure only logs; context detachment (cancel the request context mid-delay → the send still completes).
- `BaileysJSONName` table test plus the `reference`-tagged schema comparison.
## 16. Media

References: TS `lib/media-storage.ts`, `lib/chat-media.ts`, `lib/chat-media-lock.ts`, `lib/chat-media-response.ts`, `lib/media-cleanup.ts`, `lib/conversation-media-cleanup.ts`, `lib/whatsapp-media-download.ts`, `lib/generate-thumb.ts`, `lib/resource-limit.ts`, `modules/media/*`, and the media parts of `services/whatsapp.ts` (`getMessageMedia`, `getMessageMediaBinary`). Package: `internal/media`.

**Main change from TS: media is streamed.** TS read every file fully into a `Buffer`: downloads, storage reads, base64 responses and range responses. With `MEDIA_MAX_FILE_SIZE_MB` up to 1024, Go MUST NOT do that.
- Downloads go to temp files (§12.13).
- Storage objects are read through `io.ReadSeeker`/`io.ReaderAt`.
- Responses are copied from the object as one stream (§16.9).
- The base64 endpoint encodes while writing.

Only thumbnail generation reads a whole file into memory, and only for images that pass the size and pixel limits.

### 16.1 Package layout

| File | Content |
|---|---|
| `storage.go` | `Storage` interface, key encoding, driver factory |
| `storage_fs.go`, `storage_s3.go` | drivers |
| `sniff.go`, `mimeext.go` | MIME sniffing and the extension table (§16.3) |
| `locks.go` | `WithConversationMediaLock` (§16.4) |
| `retrieve.go` | `Retrieve` with in-flight de-duplication and persistence (§16.5) |
| `thumbs.go` | stored-media thumbnails (§16.6), image helpers shared with §15.7 and the profile picture (§12.15) |
| `ffmpeg.go` | ffmpeg/ffprobe runner (§16.6) and `EncodeVoice` (§15.8) |
| `cleanup.go` | conversation cleanup and orphan reconciliation (§16.7) |
| `uploads.go` | files that an agent uploads for one send (§20.3) |
| `response.go` | `ServeMedia` (ranges, headers) and the base64 writer (§16.9) |
| `handlers.go` | `GET /api/v1/media/limits`, chat media content, API media base64/binary |

### 16.2 Storage drivers and keys

```go
type ObjectInfo struct { Key string; Size int64; ModTime time.Time }
type Object interface { io.ReadSeekCloser; io.ReaderAt }
type Storage interface {
    Name() string                                  // "local" (fs driver) | "s3"
    Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
    Stat(ctx context.Context, key string) (ObjectInfo, error)   // ErrNotExist when missing
    Open(ctx context.Context, key string) (Object, error)       // ErrNotExist when missing
    Delete(ctx context.Context, key string) error               // missing is not an error
    DeletePrefix(ctx context.Context, prefix string) error      // prefix ends with "/"
    List(ctx context.Context, fn func(ObjectInfo) error) error  // every object, recursive
}
func New(cfg config.MediaStorage, driver string) (Storage, error) // builds a driver even when persistence is disabled (cleanup needs it)
func Active(cfg config.MediaStorage) Storage                       // nil when MEDIA_STORAGE_ENABLED=false; built once
```

**Key** (`StorageKey(sessionID, conversationID, waMessageID) (string, error)`, TS `mediaStorageKey`): for each part, an empty part or one over 1024 characters → error `Invalid media identity`. A part matching `^[A-Za-z0-9_-]+$` is kept as is; any other part becomes `"!" + base64.RawURLEncoding(part)`. Parts are joined with `/`. Keys therefore never contain `.` or extra separators. The **conversation prefix** is the first two parts plus `/`. The **session prefix** is the first part plus `/` (used by `cleanupSessionData`, §14.10). The third part is the **WhatsApp message id** (`message_id`), not the row id.

**fs driver** (`local`):
- root = `filepath.Abs(MEDIA_STORAGE_PATH)`; path = `filepath.Join(root, filepath.FromSlash(key))`. Directories are created with 0700.
- `Put` writes a temp file in the target directory (0600), `fsync`s it, then renames it over the target.
- `Open` returns `*os.File`. `DeletePrefix` = `os.RemoveAll` of the prefix directory, repeated when a file that is being stored came in meanwhile. `List` = `filepath.WalkDir` over regular files, reporting slash keys relative to root.
- Do not store the content type: it lives in the database row.

**s3 driver** (`minio-go/v7`):
- Endpoint: when `S3_ENDPOINT` is set, its host (with port) and `Secure = scheme == "https"`. Otherwise `s3.<S3_REGION>.amazonaws.com` with `Secure = true`.
- `BucketLookup = BucketLookupPath` when `S3_FORCE_PATH_STYLE`, else `BucketLookupDNS`. Credentials come from `credentials.NewStaticV4(S3_ACCESS_KEY_ID, S3_SECRET_ACCESS_KEY, "")`.
- `Stat` and `Delete` run under a 60 s timeout (TS `requestTimeout: 60000`). For the object that `Open` returns, the 60 s apply to the first request and then to each read, not to the whole body: the time between two reads belongs to the client, and a large file can take longer ([#147](https://github.com/benalexb/zappaz-go/issues/147)). For the same reason, `Put`, `DeletePrefix` and `List` end when S3 stands still for 60 s, and not after 60 s in all ([#151](https://github.com/benalexb/zappaz-go/issues/151)). What counts as progress: bytes that an upload sends, counted for each request in the HTTP transport, and an object that was listed. The transport is the one of minio-go without its `ResponseHeaderTimeout` of 60 s, after which minio-go would send the upload again. After the last byte of an upload, S3 has 5 minutes, because putting the parts of a large file together can take minutes. The time that the callback of `List` takes does not count.
- `Put` = `PutObject(ctx, bucket, key, r, size, PutObjectOptions{ContentType})`, plus `UserMetadata{"x-amz-acl": "private"}` when `S3_SUPPORTS_ACL` (minio-go sends `x-amz-*` keys as headers).
- `Open` = `StatObject`, which maps `NoSuchKey` to `ErrNotExist`, and then `minio.Core.GetObject` at the first read, from the current offset to the end, or to the end of the range that `ServeMedia` serves. When the connection fails before the end, the next request goes on from there with `If-Match`, up to three times in a row without progress. `*minio.Object` gives up after the first error, and does not return from a read before the buffer is full. Reading stops when the context given to `Open` ends.
- `DeletePrefix` = `ListObjects(prefix, Recursive: true)` piped into `RemoveObjects`, failing on the first error, and also when it was cut off: for Google Cloud Storage, `RemoveObjects` then ends without an error. The cleanup of a session (§14.10) uses the same driver, by its name, so that it reaches S3 in the same way as the upload did.
- `List` = `ListObjects("", Recursive: true)`.

### 16.3 MIME sniffing and file names

- `Sniff(head []byte) string`: `mimetype.Detect(head)` on the first 3,072 bytes. Return the media type without parameters (`text/plain; charset=utf-8` → `text/plain`), or `application/octet-stream` when unknown. This replaces TS `file-type`, whose results differ in names for some formats (`mimetype` says `audio/mpeg` for MP3, `audio/wav` or `audio/x-wav` for WAV). Every rule that consumes the result only uses prefixes (`image/`, `audio/`, …) or specific types that both libraries agree on (`video/webm`, `video/mp4`, `image/jpeg`).
- `SniffFile(f *os.File) string` reads the head with `ReadAt`.
- `ExtensionFor(mime) string`: `strings.TrimPrefix(mimetype.Lookup(mediaType).Extension(), ".")`, or `bin` when the type is unknown or has no extension (§15.7).
- `TypeForExtension(fileName) string`: a fixed map from lower-case extensions to types, never `mime.TypeByExtension`, whose answer depends on the host OS. Cover at least: jpg, jpeg, png, gif, webp, heic, mp4, 3gp, mov, webm, mkv, mp3, ogg, oga, opus, m4a, aac, wav, amr, pdf, txt, csv, json, xml, html, zip, rar, 7z, doc, docx, xls, xlsx, ppt, pptx, odt, ods, odp, rtf, apk, vcf.

### 16.4 Media locks

`WithConversationMediaLock(ctx, sessionID, conversationID, fn func(q *dbq.Queries, tx pgx.Tx) error) error` (TS `withConversationMediaLock`):
- one transaction, 90 s timeout;
- `pg_advisory_xact_lock_shared(hashtextextended('media-session:<sessionId>', 0))`;
- then `pg_advisory_xact_lock(hashtextextended('media:<sessionId>:<conversationId>', 0))`;
- then `fn`.

Deleting files inside `fn` is allowed. An upload is not: it can take longer than the 90 s, and would hold a database connection and keep the chat and the session from being deleted. It runs before, and then `fn` checks that the row is still there. Deletion takes the same lock, so either it finds the uploaded file, or the check finds that the row is gone and deletes the file (§16.5). Storage I/O is **never** allowed while holding the session ingestion lock (§7.4). Whole-session cleanup takes `media-session:<id>` exclusively (§14.10).

### 16.5 Retrieval

```go
type File struct {
    Size     int64
    MimeType *string
    FileName *string
    open     func(ctx context.Context) (Object, error) // each caller opens its own reader, for its own ctx
    release  func()                 // drops this caller's reference (temp files are removed at zero)
}
func (m *Service) Retrieve(ctx context.Context, sessionID, conversationID, mediaID string, listedOnly bool) (*File, error)
```

Steps (TS `retrieveChatMedia` + `retrieve`):

1. `listedOnly`: the conversation `(session, id)` must be a listed chat, else 404 `NOT_FOUND` "Media not found".
2. **De-duplicate** concurrent calls for the same `[sessionID, conversationID, mediaID]`. The retrieval runs in a goroutine and a context of its own, with a count of the callers that wait for the file or hold it: every caller gets its own `*File` and calls `release` when done. A caller whose request ends stops waiting at once, and the others still get the file. The last caller to leave cancels the download, or deletes the temp file. The persistence of step 9 counts as a caller too. `singleflight` ties the work to the caller that came first, so it does not fit here ([#148](https://github.com/benalexb/zappaz-go/issues/148)).
3. Load the media row with its message (`id`, `message_id`, `raw_content`) where the message is not deleted (and the conversation is a listed chat when `listedOnly`). None → 404 "Media not found".
4. **Stored copy.** When `Active(cfg) != nil` and the row has `storage` and `key`:
   - `row.storage != active.Name()` → 503 `STORAGE_UNAVAILABLE` "Media storage configuration changed".
   - `Stat(key)`: `ErrNotExist` → continue to step 5. Size over `MediaMaxFileSizeBytes` → 413 `PAYLOAD_TOO_LARGE` "Media exceeds N MiB". For an image, run `saveMissingThumbnail` (§16.6) by reading the object (bounded by the size check). Return a `File` whose `open` is `active.Open(ctx, key)`.
   - Any other storage error → 503 `STORAGE_UNAVAILABLE` "Media storage is unavailable" (cause logged). AppErrors pass through.
5. Session enabled (409 `SESSION_NOT_ENABLED` "Session is disabled") and connected (409 `SESSION_NOT_CONNECTED` "Session is disconnected").
6. **Download** through the engine (§12.13) into a temp file. Error mapping:
   - media-processing limit full → 429;
   - size limit → 413 "Media exceeds N MiB". TS turned this into a 404, because its downloader threw a generic error that was then swallowed (§29);
   - every other failure → debug log `Error fetching media message` with `sessionId`, `messageId` and the error text, with media URLs replaced by `[media URL]`. Then 404 `MEDIA_UNAVAILABLE` "Media is no longer available".
7. `saveMissingThumbnail` for images (reads the temp file).
8. `assertMediaExists` (404 "Media not found"), for every caller, also for a stored copy. Return the temp-file `File`.
9. **Persist** when storage is active, in the background, after the callers have their file (`key = StorageKey(sessionID, conversationID, message_id)`):
   1. In a chat transaction (session lock), check that the media row exists with a non-deleted message, else end here. Set `storage_status = 'pending'`, `revision + 1` on the media row, the message row and the conversation. Publish `ChatChange{ConversationID, MessageID, MediaID, Source: update}`.
   2. `Put(key, tempFile, size, mimeType ?? "application/octet-stream")`, with no lock and no database connection.
   3. Under `WithConversationMediaLock`, also when 2 was canceled: check the row again. When it is gone, `Delete(key)`, unless the message is back under the same key, as after a new login. Otherwise set `storage = active.Name()`, `key`, `persisted_at = now`, `storage_status = 'ready'`, `revision + 1` on media, message and conversation. Publish the same ChatChange.
   4. Any error in 1 to 3: log error `Media persistence failed` with `sessionId` and `mediaId`, except when the server stops. In a chat transaction (90 s, or 2 s when the server stops) set `storage_status = 'failed'` with revision bumps; skip it when the media row is gone or no longer `pending`, because a canceled commit of 3 can still have succeeded. Publish. The response serves the downloaded bytes in any case (TS parity).
   5. At most 16 files are stored at a time, so that a slow storage cannot fill the disk with temp files. For more, the callers wait up to 10 s for a place, as a brake that is shorter than the shutdown (§8.12). Then they get the file without a copy, and a warning is logged. The next request tries again.
   6. The transactions of 1, 3 and 4 and that of the thumbnail (step 7) use at most 4 database connections together. They can wait for a lock for long, and would leave no connection for the rest of the server.
   7. Until the persistence ends, new callers share the temp file. When the server stops, `StopStoring` waits 5 s and then cancels the rest, which become `failed` (§8.12). Each of their last two transactions then has 2 s, because the pool closes only when all connections are back. The next request for such a file downloads and stores it again.

**Engine-side requirement** (add to §12.13 step 3). Before calling `DownloadToFile`, validate the sub-message's `DirectPath`: parse `"https://media.invalid" + directPath`. It must succeed with host `media.invalid`, no user info, and a path starting with `/`. A failure → treat as unavailable (TS `validateMediaDestination`).

Reason: whatsmeow builds `https://<media host><directPath>…`, so a crafted direct path such as `@attacker.example/…` would change the host. Also call `cli.SetMediaHTTPClient(outbound.MediaHTTPClient())` when building each client (§12.5): it is a client whose dialer only connects to public addresses (§18.2), with no proxy and at most 3 redirects. Every redirect is re-checked by the dialer.

**API media routes** (`internal/waapi`, guards `rate → session → sessionAuth`, §19):
- `GET /api/v1/session/{sessionId}/message/{messageId}/media/binary` and `…/media/base64`.
- `FindLegacyMessage(sessionID, messageId)` (409 `AMBIGUOUS_MESSAGE_ID` on two matches). If nothing is found, or the message has no media row → 404 `NOT_FOUND` "Media unavailable or expired".
- Otherwise `Retrieve(sessionID, message.conversation_id, media.id, listedOnly=false)`, so groups are allowed here.
- binary → `ServeMedia` (§16.9).
- base64 → 200 `{status:"success", data:{media:"<base64>", mimeType, fileName}}`. `mimeType` = the row's type, else `Sniff` of the head, else the file-name extension, else `null` (debug log `Media MIME type is unknown`). Streamed: write the JSON prefix, then copy the object through `base64.NewEncoder(base64.StdEncoding, w)`, then the suffix with `mimeType` and `fileName` JSON-encoded. Set `Content-Type: application/json` and no `Content-Length`.

**Chat media route** `GET /api/v1/session/{sessionId}/conversations/{conversationId}/media/{mediaId}/content` (guards `rate → session → sessionAuth`) → `Retrieve(…, listedOnly=true)` → `ServeMedia`.

**Limits route** `GET /api/v1/media/limits` (guards `rate → auth → role(user, admin)`) → `{status:"success", data:{maxFileSizeBytes, maxFileSizeMb}}`.

### 16.6 Thumbnails, image helpers and ffmpeg

**Stored-media thumbnail** (`GenerateThumb(b []byte) (*Thumb, error)`, TS `generateThumb`):
1. Acquire the media-processing semaphore without waiting (full → 429).
2. `image.DecodeConfig` (jpeg, png, gif, webp): more than 40,000,000 pixels, or 65,535 on one side → error. Scaling needs memory for each pixel of a side, so a file of 10 KB with one long line could use up the memory. Decode.
3. For JPEG, apply the EXIF orientation (TS `autoOrient: true`). Write a minimal reader, `exifOrientation([]byte) int`: the APP1 `Exif\0\0` segment, TIFF byte order, IFD0 tag `0x0112`. Apply the 8 orientations with a small rotate/flip helper. Do not add an EXIF library.
4. Try, in order, (max side, JPEG quality) = (64, 50), (64, 30), (48, 30), (32, 20), (16, 15). Fit inside `size × size` without enlarging: `scale = min(size/w, size/h, 1)`, dimensions `max(1, round(w × scale))` × `max(1, round(h × scale))`. Resize with `draw.CatmullRom`. Encode JPEG. Return the first result whose **base64** length ≤ 4,096 as `{thumbnail_base64, thumbnail_mime_type: "image/jpeg", thumbnail_width, thumbnail_height}`.
5. None fits → error `Generated thumbnail exceeds the 4 KB base64 limit`.

**`saveMissingThumbnail(media, bytes)`** (TS):
- Only for `kind = image` rows whose `thumbnail_base64` is NULL or `''`.
- Generate the thumbnail. Then, in a chat transaction, update the row `WHERE id = … AND session_id = … AND conversation_id = … AND (thumbnail_base64 IS NULL OR thumbnail_base64 = '')`, with its message not deleted: set the four columns and `revision + 1`. When a row was updated, also bump the **message** revision (not the conversation: TS parity) and publish `ChatChange{ConversationID, MessageID, MediaID, Source: update}`.
- Errors → warn `Thumbnail generation failed`. They never fail the request.

**Profile picture** (§12.15): decode with the same decoders, centre-crop to a square (sharp's default `cover` crops the centre), resize to 640×640 with `CatmullRom`, encode JPEG quality 50. Reject inputs over 40,000,000 pixels with 400 `BAD_REQUEST` "Invalid image".

**ffmpeg runner** (`Run(ctx, bin string, args []string, stdin io.Reader, maxOut int64) ([]byte, error)`):
- `exec.CommandContext` with a 30 s timeout; `cmd.Cancel` sends SIGKILL; `WaitDelay = 5 s`; stderr discarded; output capped at `maxOut`.
- Errors: `ErrToolMissing` (wraps `exec.ErrNotFound`), `ErrTimeout`, `ErrOutputTooLarge` and `ErrFailed` (non-zero exit).
- At startup, log at info whether `ffmpeg` and `ffprobe` were found (`exec.LookPath`). When one is missing, log at warn: `Voice notes, video thumbnails and audio durations are disabled`.

A cut output is returned together with the error, for the callers that want its start.

Helpers built on it:
- `VideoThumb(ctx, path)`: §15.7, max output 1 MiB.
- `AudioSeconds(ctx, path)`: `ffprobe -v error -show_entries format=duration -of default=noprint_wrappers=1:nokey=1 <path>`; parse the float; reject NaN, negative values or values over 2^32−1.
- `EncodeVoice`: §15.8.
- `encodeSpeech` (`speech.go`, §9.10): any recording to mono MP3 at 16 kHz and 48 kbit/s without metadata, for a provider that transcribes it. It reads a file, because MP4 needs seeking, and only with a whitelist of formats and the `file` protocol, because a playlist from a contact could name files of the server. It runs through `sh` with `ulimit -v 786432` and has `-max_alloc 50000000`, because a small file can make ffmpeg use gigabytes. More than 15 minutes → 400 `AI_AUDIO_TOO_LONG`; the 30 s limit → 429, because another try can work. It has its own semaphore (§16.8), taken before the file is copied.
- `viewPDF`: `pdfinfo <path>` for the pages, then `pdftotext -enc UTF-8 <path> -` for at most 80,000 bytes, 15 s for both. They run through `sh` with `ulimit -v 524288`, because a small PDF can make them use gigabytes.

Inputs that need seeking are written to a 0600 temp file under `os.TempDir()/zappaz`, removed on every path.

### 16.7 Cleanup

**Conversation media cleanup** (`CleanupConversation(ctx, sessionID, conversationID) bool`, TS `cleanupConversationMedia`). It runs even when persistence is disabled, because deleting files that were saved earlier is explicit:
1. Under `WithConversationMediaLock`, load the conversation-deletion receipt. If it is missing or `files_deleted_at` is set, return true.
2. For each name in `storages`: `local` → fs driver, `s3` → s3 driver (built from config even when persistence is off; a missing S3 setting is an error); any other name → error `Unknown media storage configuration`. Call `DeletePrefix(conversation prefix)`.
3. Set `files_deleted_at = now`; return true.
4. Any error → log error `Conversation media cleanup pending; durable job will retry` with `sessionId` and `conversationId`; return false.

**Retry worker** (`CleanupPendingReceipts(ctx) error`, TS `startConversationMediaCleanup`): runs once at startup and then every minute (§22). No overlapping runs (an `atomic.Bool`). Each run processes the 50 receipts with `files_deleted_at IS NULL`, oldest `deleted_at` first. Errors → `Conversation cleanup worker failed`.

**Orphan reconciliation** (`ReconcileOrphans(ctx)`, TS `reconcileMediaFiles`, called by the hourly job, §22). Only when storage is active. `List` every object; for each:
- The key must have exactly 3 parts. Decode each part: a leading `!` means base64url; invalid → skip. Re-encoding with `StorageKey` must give the same key, else skip (foreign file).
- Skip objects modified within the last 24 h: an upload whose database commit is still in flight must not be deleted.
- Keep the object when a message `(session_id, conversation_id, message_id)` exists and is not deleted. Otherwise `Delete` it; errors → log error `Media orphan cleanup failed; inventory will retry` and continue.

### 16.8 Processing limits

Package `internal/limits` (TS `resource-limit.ts`), shared by `media`, `outbound`, `wa` and `webhooks` so none of them imports another for it. `Outbound` and `MediaProcessing` are **non-blocking**: when full, the caller gets 429 `RATE_LIMITED` "Resource capacity exceeded; retry later", or skips optional work.

| Semaphore | Size | Used by |
|---|---|---|
| `Outbound` | 16 | every SSRF-client request (§18): webhooks, link previews, media URLs, geocoding, display pictures |
| `MediaProcessing` | 4 | WhatsApp media downloads (§12.13), `GenerateThumb`, `EncodeVoice`, profile picture conversion. Optional work (outbound media extras §15.7, incoming chat thumbnails §13.10) skips when full instead of failing |
| `Search` | 4 | the message search of MCP (§20.3). A caller waits up to 20 seconds, then gets the 429 |
| `AI` | 16 | requests to AI providers (§9.9), as `Search`. They can take a minute, so they do not take the slots of `Outbound` |
| `Speech` | 2 | converting a recording for a provider (§9.10), as `Search`. A long one takes seconds, and the work that uses `MediaProcessing` would fail meanwhile |
| `View` | 1 | an image or a PDF for `get_message_media` (§20.3), as `Search`. A large image needs hundreds of megabytes for a moment |

Implement with a buffered channel and `select { case ch <- struct{}{}: … default: … }`. The release function is idempotent (`sync.Once`).

### 16.9 Serving media (`ServeMedia`)

Port TS `mediaResponse` exactly, but stream the bytes:

1. `mediaType` = the row's MIME up to the first `;`, trimmed and lower-cased. It is **safe inline** when it matches `^(image/(jpeg|png|gif|webp)|audio/(mpeg|ogg|mp4|wav|webm)|video/(mp4|webm|ogg))$`.
2. Headers:
   - `Content-Type`: the media type when safe inline, else `application/octet-stream`;
   - `Cache-Control: private, no-store`;
   - `X-Content-Type-Options: nosniff`;
   - `Accept-Ranges: bytes`;
   - `Content-Disposition: <inline|attachment>; filename*=UTF-8''<EncodeURIComponent(name)>`. Here `name` = the file name or `media`; every character with code < 32, `"`, `\` or `/` becomes `_`; the result is cut to 200 UTF-16 units without splitting a surrogate pair. `jsutil.EncodeURIComponent`, §13.1.
3. `Range` header (single range only, no `If-Range`). Port this rule exactly; do **not** use `http.ServeContent`, which supports multiple ranges and answers 416 with a text body:
   - regex `^bytes=(\d*)-(\d*)$`. No match, or both numbers empty → 416.
   - With a start: `start = a`, and `end = min(size−1, b)` when `b` is given, else `size−1`. Suffix form: `start = max(0, size − b)`, `end = size−1`.
   - Invalid → 416 (`apperr.RangeNotSatisfiable(size)`: JSON error body plus `Content-Range: bytes */<size>`): numbers that do not fit in int64, `start >= size` (so every range on an empty file), `end < start`, or the suffix form with `b == 0`.
   - Valid → 206 with `Content-Range: bytes <start>-<end>/<size>`.
4. `Content-Length` = the byte count; status 200 or 206; body = `obj.Seek(start, io.SeekStart)`, then `io.CopyN(w, obj, length)`. Not `ReadAt`: the S3 driver sends one request for each. A failure of the storage in the middle is logged, because the status is already 200.
5. `HEAD` gets the same headers and no body (register the routes so chi answers HEAD, e.g. with `middleware.GetHead` on these routes).

### 16.10 Tests

- `StorageKey`: safe parts, encoded parts (`.`, `/`, unicode), empty part and 1,025-character errors, prefix helpers.
- fs driver against `t.TempDir()`: put/stat/open/delete/prefix delete/list, atomic replace, 0600 permissions.
- s3 driver: an integration test behind the build tag `s3` using MinIO from `docker-compose.dev.yml`, plus an `httptest` fake for the ACL header, the path style, and calls that take longer than the timeout or stand still.
- `Retrieve` with a fake engine and fake storage: storage hit, storage name mismatch (503), oversize stored object (413), storage error (503), missing object → download, session disabled/disconnected (409), download failure (404 `MEDIA_UNAVAILABLE`), persistence success (pending → ready, three ChatChanges' worth of revisions), persistence failure (failed status, bytes still served), persistence in the background (callers served before it ends, message deleted meanwhile, more than 16 files, a locked session, server stop), message deleted during the download (404), concurrent callers share one download (count fake calls), also when one of them leaves, and the temp file disappears after the last release.
- `GenerateThumb`: a large PNG gives ≤ 4,096 base64 characters; EXIF orientations 1 to 8 (fixtures produced in the test by writing a JPEG and patching in the APP1 segment); 40 M pixel guard; semaphore full → 429.
- `ServeMedia`: every range case from TS `test/**/chat-media-response*.test.ts` (copy them), unsafe type served as an attachment, file-name sanitizing and encoding, HEAD.
- The base64 route streams a 5 MiB file with a constant memory profile (`testing.AllocsPerRun` is not needed; assert the JSON is valid and the payload round-trips).
- Cleanup: receipts with `local` and `s3`, unknown storage name, failure keeps `files_deleted_at` NULL; orphan reconciliation skips recent files, foreign keys and live messages.
## 17. Webhooks

References: TS `modules/webhooks/*`, `modules/global-webhooks/*`, `common/webhook-headers.ts`, `common/pagination.ts`, `lib/webhook-log-events.ts`, `lib/webhook-log-publisher.ts`, `WhatsappSession.forwardEvent`/`logWebhookEvent`/`resendWebhookEvent`, `WhatsappService.processSessionEvent`/`forwardToGlobalWebhooks`/`resendWebhookEvent`, and `modules/docs/webhook-payloads.ts`. Package: `internal/webhooks`.

### 17.1 Model

- **Session webhooks** (`webhooks` table) belong to one session. Every delivery attempt writes a `webhook_logs` row, which the UI lists, streams live (§11 `logs.entry`) and can retry.
- **Global webhooks** (`global_webhooks`, admin only) receive events from every session. They have no logs and no retry.
- Both use the same `events` map (the 26 keys below, each a boolean defaulting to `false`) and `headers` map. The optional secret is stored **inside** `headers` under `X-Zappaz-Webhook-Secret`.
- The **26 event keys**, in TS schema order: `call`, `blocklist.set`, `blocklist.update`, `chats.delete`, `chats.phoneNumberShare`, `chats.update`, `chats.upsert`, `connection.update`, `contacts.update`, `contacts.upsert`, `group-participants.update`, `group.join-request`, `groups.update`, `groups.upsert`, `labels.association`, `labels.edit`, `message-receipt.update`, `messages.delete`, `messages.media-update`, `messages.reaction`, `messages.send`, `messages.update`, `messaging-history.set`, `presence.update`, `inbound-message.upsert`, `outbound-message.upsert`. Keep them in one Go slice (`webhooks.EventNames`) used by validation, the dispatcher, the OpenAPI document and MCP.

### 17.2 Validation and DTOs

Port `common/webhook-headers.ts`:
- `secret`: string 1..2048 of visible ASCII only (`[\x21-\x7e]`, message `Use visible ASCII characters, without spaces`); nullable.
- `headers`: an object whose keys match ``^[!#$%&'*+.^_`|~0-9A-Za-z-]+$`` and are ≤ 100 long, and whose values are strings ≤ 2048 without `\r` or `\n`. At most 20 keys, and none of `host`, `connection`, `content-length`, `transfer-encoding`, `proxy-authorization`, `upgrade` or `x-zappaz-webhook-secret` (case-insensitive). Refinement message: `At most 20 headers; transport and webhook secret headers cannot be overridden`.
- `url`: `OutboundUrlSchema` (§18.4).
- `events`: an object with the 26 optional booleans, each defaulting to `false`. Unknown keys are stripped: the TS schema is not strict. Store all 26 keys.
- Pagination (`common/pagination.ts`): `page` matches `^[1-9]\d{0,4}$` and ≤ 10000 (default `"1"`); `pageSize` matches `^[1-9]\d{0,2}$` and ≤ 100 (default `"100"`). They are echoed back **as strings**.

`webhookHeaders(headers, secret)` = `headers` plus `X-Zappaz-Webhook-Secret: secret` when `secret` is a non-empty string.

`publicWebhook(row)` = the row with `headers` minus the secret key, plus `secret: <value or null>`. The secret **is** returned to authorized callers (TS parity: the UI shows it).

JSON shapes:
- Webhook: `{id, url, enabled, createdAt, events, waSessionId, headers, displayName, secret}`.
- Global webhook: `{id, url, enabled, events, createdAt, headers, secret}`.
- Webhook log: `{id, webhookId, createdAt, response, url, event, sessionId, webhookDisplayName, waSessionEventId: null, payload, messageId, parentLogId}`. `waSessionEventId` is always `null`: the column was dropped (§7), but the frontend schema still requires the key.

### 17.3 The dispatcher (`Forwarder`)

```go
type Dispatcher struct { /* … */ }
func (d *Dispatcher) Forward(sessionID, event string, payload any) // implements wa.Forwarder; never blocks
func (d *Dispatcher) Reload(ctx context.Context, sessionID string) error // re-read the session's webhooks
func (d *Dispatcher) ReloadGlobal(ctx context.Context) error
func (d *Dispatcher) Unload(sessionID string) // stop the session's workers, discard their queues
func (d *Dispatcher) Shutdown(ctx context.Context) // drain with a deadline, §3
```

**Forward** (TS `forwardEvent` without `resend`):
1. Unknown event name → drop silently (TS `Object.hasOwn(WebhookEventsSchema.shape, event)`).
2. Session not enabled in the engine → warn `Prevented forwarding event: <event>, session must be enabled.` (with `sessionId`) and drop. Global webhooks are skipped too (TS returned before `onEventForwarded`).
3. `body, err := json.Marshal(payload)` **now**, so later mutation cannot affect it. On error, log an error and drop. Take the session snapshot `{id, status, jid}` from the engine now as well. TS read it at send time, after earlier deliveries; taking it at event time is more accurate.
4. Fan out to **destinations**: each session webhook with `enabled && events[event]`, and each global webhook with `enabled && events[event]` that passes the global rule (§17.7). Push `{event, body, session, enqueuedAt}` onto the destination's queue with a non-blocking send.

**Destinations and workers.** Every webhook (session or global) has its own worker goroutine and a buffered queue of 1,000 items.
- Order is preserved per destination, and a slow endpoint only delays itself. In TS, every event was delivered in its own fire-and-forget task, so deliveries could interleave and run out of order.
- Workers are created by `Reload`/`ReloadGlobal`, which run on session load (§12.2 `Load`), after every webhook create/update/delete, and at startup for global webhooks. A reload keeps workers whose webhook still exists and swaps in the new config (url, headers, enabled, events). It stops removed ones; their queued items are discarded.
- `Unload` (session disabled, archived, deleted, or the process stopping) stops all of a session's workers.

**Overflow.** A full queue drops the new item. Log warn `Webhook delivery queue full; events dropped` with `webhookId`, `sessionId`, `event` and a running count, at most once per minute per destination. No log row is written: a log row in the hot path would make the overload worse.

**Concurrency.** Deliveries acquire a **blocking** semaphore `WebhookDelivery` (16 slots, context-aware) instead of the non-blocking interactive `Outbound` limiter (§16.8). TS shared one non-blocking limit, so webhook bursts made API link previews fail with 429, and vice versa. Workers wait for a slot instead of losing the event.

### 17.4 Delivery to a session webhook

`deliver(ctx, hook, item, resend *resendInfo) (*LogDTO, error)` (TS loop body + `logWebhookEvent`):

1. `POST hook.url` (or `resend.url`) through the SSRF client (§18) with:
   - headers `Content-Type: application/json`, `Accept: application/json, text/plain, */*` and `User-Agent: zappaz/<version>`, then the webhook's `headers` (which override; they may include the secret);
   - body `{"event": …, "payload": <raw body>, "session": {"id", "status", "jid"}}`;
   - redirects not followed;
   - 15 s total deadline;
   - at most 64 KiB of the response body read, then discarded. TS failed on a larger body; Go records the status anyway.
2. **Policy refusals before any request**: URL not permitted, DNS resolving to a non-public address, or a forbidden header. Log warn `Error forwarding event: <event>, webhook: <id>` with `url`, `sessionId` and `error`. Write **no** log row (TS: these were not `AxiosError`s).
3. Otherwise write a `webhook_logs` row for every attempt: success, HTTP error, timeout or network error.
   - `id` = UUID v7; `event`; `url` = the URL used; `parent_log_id` = the retried log's id or NULL; `session_id`; `webhook_id`; `webhook_display_name`.
   - `response` = `{"status": <int or null>, "data": null, "headers": <object or null>}`. `headers` holds the response headers with lower-case names: one value as a string, several values as an array of strings for `set-cookie` and as a `", "`-joined string otherwise. `null` when there was no response.
   - `payload` = the raw body (JSON `null` when the payload was null), with U+FFFD for each NUL, which `jsonb` refuses (§14.2). The delivery itself has the NUL. `message_id` = `payload.message.messageId`, else `payload.data.key.id` (string values only), else NULL.
4. Then publish `WebhookLogCreated{Log}` (realtime `logs.entry`, §11) and `AppInvalidation{Resource: logs, SessionID, WebhookID, OwnerID, Origin: nil}`. A failure to write the row → warn `Error logging webhook event: <event>, webhook: <id>`.
5. Logging: 2xx → info `Forwarded event: <event>, webhook: <id>`. Any other status or error → warn `Error forwarding event: <event>, webhook: <id>` with `url`, `sessionId` and `error`.
6. Delivery never retries automatically (TS parity). Users retry from the logs.

### 17.5 Session webhook routes

All of them sit under `/api/v1/session/{sessionId}/webhook` with the `webhookMiddlewares` stack (rate limit → session → session auth → enabled session, §19). Success bodies:

| Method and path | Behaviour | Response |
|---|---|---|
| `GET /` | query `page`, `pageSize`; `ORDER BY` none in TS (use `created_at, id` for stability) | 200 `{status:"success", data:[Webhook], page, pageSize, total}` |
| `POST /` | `CreateWebhookBodySchema`: `url`, `displayName?`, `events`, `enabled` (default `false`), `secret?` (nullable), `headers` (default `{}`). Then, in one transaction holding `webhook-quota:<ownerUserId>` (§7.4): if the owner has ≥ 100 webhooks or the session has ≥ 20 → 429 `WEBHOOK_LIMIT_REACHED` "Webhook quota exceeded (100 per user, 20 per session)"; insert. After commit: `Reload(sessionID)` when the session is enabled; publish `AppInvalidation{webhooks, sessionId, ownerId}`. Session row missing → 404 "Session not found" | 201 `{status:"success", data: Webhook}` |
| `GET /{webhookId}` | by `(id, wa_session_id)`; missing → 404 "Webhook not found" | 200 `{status:"success", data: Webhook}` |
| `PUT /{webhookId}` | `UpdateWebhookBodySchema` (every field optional; `secret`: omitted keeps it, `null` removes it, a string replaces it). Missing → 404 "Webhook not found". Apply only the fields present. As in TS, `url` and `displayName` apply only when truthy, so an empty `displayName` is ignored. When `headers` or `secret` is present: `headers = webhookHeaders(body.headers ?? publicWebhook(existing).headers, secret === undefined ? currentSecret : secret)`. Then `Reload`, invalidate. | 200 `{status:"success", data: Webhook}` |
| `DELETE /{webhookId}` | missing → 404 "Webhook not found"; delete (logs cascade); `Reload`; invalidate | 200 `{status:"success", message:"Webhook deleted"}` |
| `GET /{webhookId}/logs` | query `event?`, `status?`, `page`, `pageSize`, `startDate`, `endDate`. Defaults computed per request: start = now − 30 days at 00:00, end = today 23:59:59.999, both in the **server's local zone**, as Luxon did; use UTC in Docker. Check order as in TS: first `start < end` (an invalid date also fails this check) → 400 `BAD_REQUEST` "Start date must be before end date"; then both valid ISO-8601 → else 400 "Start and end date must be valid ISO 8601 dates". Filter: `session_id`, `webhook_id`, `event` when given; `(response->>'status') = <status>` when `status` is given (a non-integer `status` matches nothing); `created_at` between start-of-day(start) and end-of-day(end). Order `created_at DESC, id DESC` | 200 `{status:"success", data:[WebhookLog], page, pageSize, total}` |
| `GET /{webhookId}/logs/{logId}` | by `(id, webhook_id, session_id)`; missing → 404 "Webhook log not found" | 200 **bare** `WebhookLog` (no `status` wrapper, TS parity) |
| `POST /{webhookId}/logs/{logId}/retry` | see below | 200 `{status:"success", data: WebhookLog}` |

**Retry** (TS `resendWebhookEvent`):
1. The session must be loaded in the engine, else 404 "Session not found".
2. Load the log by `(id, webhook_id, session_id)` with its webhook. Missing, or `payload` NULL → 404 "Webhook log not found or has no payload to retry".
3. An unknown event name → warn `WebhookLog has unknown event: <event>` and the same 404.
4. Deliver **synchronously**, bypassing the queue and ignoring `enabled`/`events` (TS `resend`). URL = the log's `url`, else the webhook's. The payload is the stored JSON as is, not normalized again; the session snapshot is the current one. `parent_log_id` = this log's id.
5. Return the new log row. A policy refusal (no row written) → the same 404, as TS returned `null`.

The legacy TS branch that rebuilt `base64Media` for old logs is dropped (§29): those logs replay as stored.

### 17.6 Payload catalog

The body is `{event, payload, session}` for session webhooks and `{event, session, payload}` for global ones (§17.7). `payload` per event is listed below. "Reference" is `MessageReference` (§13.6); "normalized message" is `WebhookMessage` (§13.12). The engine section that emits each event is in brackets.

| Event | Payload | Emitted by |
|---|---|---|
| `connection.update` | `{connection: "connecting"\|"open"\|"close", qr: <string\|null>, isNewLogin: <bool, only on pairing>, lastDisconnect: null \| {statusCode, reason, date}}` | §12.6, §12.7 |
| `inbound-message.upsert`, `outbound-message.upsert` | `{message: <normalized message>}` | §12.9 message pipeline |
| `messages.send` | `{message: <normalized message>}` | §15.1 step 8 |
| `messages.update` | `{messages: [{…reference, status?: "error"\|"pending"\|"sent"\|"delivered"\|"read"\|"played", pollVotes?: […], location?: {latitude, longitude}}]}`; revoke and edit send the bare reference | receipts in DMs, revoke/edit, poll votes (§12.9) |
| `message-receipt.update` | `{receipts: [{…reference, recipientId, deliveredAt, readAt, playedAt}]}` | receipts in groups and broadcast lists (§12.9) |
| `messages.reaction` | `{reactions: [{…reference, sender: {id, fromMe}, emoji, timestamp}]}` | §12.9 |
| `messages.delete` | `{keys: [{remoteJid, fromMe, id, participant}]}` or `{jid, all: true}` | `DeleteForMe`, `ClearChat` (§12.9) |
| `messages.media-update` | `[{key: {remoteJid, fromMe, id, participant}, media: {directPath} \| null, error: {code, message} \| null}]` | every `*events.MediaRetry` (§12.13); TS forwarded Baileys' event after re-upload requests. **Update the §12.9 table row for `MediaRetry` to forward this.** |
| `messaging-history.set` | `{syncType, progress, chunkOrder, conversations, contacts, messages}` (counts) | §12.10, only with `syncFullHistory` or for older messages on request |
| `chats.update` | `[{id, archived?, muteEndTime?, pinned?, unreadCount?}]` | app-state chat events (§12.9) |
| `chats.delete` | `[jid]` | `DeleteChat` (§12.9) |
| `contacts.upsert` | `[{id, lid, phoneNumber, name}]` | app-state contacts (§12.9) |
| `contacts.update` | `[{id, notify}]` or `[{id, imgUrl: "changed"\|"removed"}]` | push names and pictures (§12.9) |
| `groups.upsert` | `[GroupDTO]` | `JoinedGroup` (§12.9, GroupDTO §12.15) |
| `groups.update` | `[{id, author, …changed fields}]` | `GroupInfo` (§12.9) |
| `group-participants.update` | `{id, author, participants: [jid], action: "add"\|"remove"\|"promote"\|"demote"}` | `GroupInfo` (§12.9) |
| `presence.update` | `{id, presences: {<jid>: {lastKnownPresence, lastSeen?}}}` | §12.11 |
| `call` | `[CallDTO]` | §12.12 |
| `blocklist.set` | `{blocklist: [jid]}` | §12.9 |
| `blocklist.update` | `{blocklist: [jid], type: "add"\|"remove"}` | §12.9 |
| `labels.edit` | `{id, name, color, deleted, predefinedId}` | §12.9 |
| `labels.association` | `{association: {type: "chat", chatId, labelId}, type: "add"\|"remove"}` | §12.9 |
| `chats.upsert`, `chats.phoneNumberShare`, `group.join-request` | **never emitted**. whatsmeow has no equivalent: Baileys produced `chats.upsert` mainly from history sync, which Go summarizes in `messaging-history.set`. The flags stay valid so existing configurations load. | — |

Write one Go type per payload in `internal/webhooks/payloads.go` (or next to the emitter in `wa/normalize`), with JSON tags matching this table, and keep a golden JSON test per event.

**Docs update**: replace the "Outros eventos" paragraph of `webhook-payloads.ts` (now part of the OpenAPI description, §21) with this table (in English, §29.7 entry 55), including the never-emitted events. Also replace the sentence that payloads "variam conforme o WhatsApp e o Baileys" with one saying the shapes above are stable. Replace "Socket.IO" with "WebSocket" in that text.

### 17.7 Global webhooks

**Routes** (`/admin/webhook`, guards auth → admin, §19):

| Method and path | Behaviour | Response |
|---|---|---|
| `GET /admin/webhook` | all rows, `publicWebhook` | 200 **bare array** `[GlobalWebhook]` |
| `POST /admin/webhook` | `CreateGlobalWebhookBodySchema`: `url`, `events`, `enabled` (default false), `secret?`, `headers` (default `{}`); transaction holding `global-webhook-quota`: ≥ 50 rows → 429 `WEBHOOK_LIMIT_REACHED` "Maximum 50 global webhooks"; insert; `ReloadGlobal` | 201 `{status:"success", data: GlobalWebhook}` |
| `PUT /admin/webhook/{webhookId}` | `UpdateGlobalWebhookBodySchema`, same update rules as session webhooks; missing → 404 "Global webhook not found"; `ReloadGlobal` | 200 `{status:"success", data: GlobalWebhook}` |
| `DELETE /admin/webhook/{webhookId}` | missing → 404 "Global webhook not found"; `ReloadGlobal` | 200 `{status:"success", message:"Global webhook deleted"}` |

**Forwarding rule** (TS `processSessionEvent` + `forwardToGlobalWebhooks`), applied in `Forward` after the session check:
- `connection.update`: when `payload.connection` is missing or `connecting`, do not forward to global webhooks. Otherwise the snapshot `status = payload.connection` and the payload is **omitted**: the body is `{event, session}`.
- Other events: `status` = the runtime status.
- When `status == "open"`, the snapshot needs the session JID. If the runtime has none yet, wait up to 5 s (poll every 500 ms) **in the destination worker**, never in `Forward`. Still missing → warn `Error forwarding event: <event>, global webhook: <id>` with `error: "session jid not ready"` and skip.
- Body `{event, session: {id, jid, status}, payload}`, with the same headers as §17.4.
- Only status **200** counts as success (TS threw on any other status, 201 and 204 included). Success → info `Forwarded event: <event>, global webhook: <id>` with `sessionId`, `sessionStatus`, `webhookId` and `webhookUrl`. Failure → warn `Error forwarding event: <event>, global webhook: <id>` with the same fields plus `error`.
- No log rows and no realtime events.

The `ChatChange{State}` publish that TS did inside `processSessionEvent` belongs to the engine (§12.7), not to the dispatcher.

### 17.8 Tests

- Validation: header name/value rules, 20-header limit, forbidden headers (each case), secret charset, `page`/`pageSize` strings, unknown event keys stripped, all 26 stored.
- CRUD against a real database: quota 100/20 under concurrent creates (exactly the limit succeeds), secret preserved/removed/replaced, empty `displayName` ignored, reload called, invalidation published.
- Dispatcher with `httptest` servers (through the SSRF test hook):
  - order preserved per destination; a slow destination does not delay another;
  - overflow drops and logs once;
  - disabled session drops;
  - unknown event drops;
  - log row fields for 200, 500, 302 (not followed), timeout (status null) and a 1 MiB response (status kept);
  - policy refusal writes no row;
  - realtime `logs.entry` published.
- Retry: new row with `parent_log_id`; missing payload → 404; unknown event → 404; disabled webhook still retried.
- Global: 201 counts as failure; `connecting` skipped; payload omitted for `connection.update`; jid wait with a fake engine (ready after 1 s → delivered; never → skipped).
- Golden JSON per event type in §17.6.
## 18. Outbound HTTP policy (SSRF)

References: TS `lib/outbound-policy.ts`, `lib/axios-instance.ts`, `lib/resource-limit.ts`. Package: `internal/outbound`.

Every request whose URL comes from a user or from WhatsApp content goes through this package:
- webhook deliveries (§17);
- media sources given as URLs (§15.7);
- link previews (§15.3);
- geocoding (§15.9);
- AI providers (§9.9);
- display picture downloads and uploads (§12.15);
- whatsmeow's media HTTP client (§16.5).

**No other package may create an `http.Client` for outbound traffic.** Add a lint check for this: a `forbidigo` rule for `http.Get`, `http.DefaultClient` and `&http.Client{` outside `internal/outbound` and tests.

### 18.1 Address and URL policy

`IsPublicAddress(ip netip.Addr) bool` (TS `isPublicAddress`):
- IPv4: not in `0.0.0.0/8`, `10.0.0.0/8`, `100.64.0.0/10`, `127.0.0.0/8`, `169.254.0.0/16`, `172.16.0.0/12`, `192.0.0.0/24`, `192.0.2.0/24`, `192.88.99.0/24`, `192.168.0.0/16`, `198.18.0.0/15`, `198.51.100.0/24`, `203.0.113.0/24` or `224.0.0.0/3`.
- IPv6: inside `2000::/3` and not in `2001::/23`, `2001:db8::/32`, `2002::/16` or `3fff::/20`.
- IPv4-mapped IPv6 (`::ffff:a.b.c.d`) and NAT64 addresses fall outside `2000::/3`, so they are **not** public: do not unmap them (TS parity, and safer).
- Zones (`%eth0`) → not public.

`ValidateURL(raw string) (*url.URL, error)` (TS `validateOutboundUrl`):
- the URL must parse, with scheme `http` or `https` (case-insensitive) and no user info;
- when the host is an IP literal (brackets removed), it must be public;
- else 400 `BAD_REQUEST` "Invalid outbound URL" (does not parse) or "Outbound destination is not permitted".

Host names are checked at dial time (§18.2), not here.

### 18.2 Dialer

`safeDialer.DialContext(ctx, network, addr)`:
1. Split host and port. An IP literal must be public. A name is resolved with `net.DefaultResolver.LookupNetIP(ctx, "ip", host)`, and **every** returned address must be public, else `ErrNotPermitted` (TS `resolvePublicAddresses`: any non-public address rejects the whole name, which defeats mixed-answer rebinding).
2. Filter by the requested family (`tcp4`/`tcp6`). Nothing left → `No permitted address for requested family`.
3. Dial the resolved IPs **directly**, in order, with a `net.Dialer{Timeout: 10 s, Control: verify}`. `verify` re-checks the actual socket address with `IsPublicAddress`, as defence in depth. Never let the transport re-resolve the name.

### 18.3 Client

```go
type Client struct { /* … */ }
func New(opts Options) *Client // Options{AllowPrivate bool /* tests only */, Limiter *limits.Semaphore, Blocking bool}
func (c *Client) Do(ctx context.Context, req *http.Request, maxBody int64) (*Response, error) // Response{Status int, Header http.Header, Body []byte, Truncated bool}
func (c *Client) Stream(ctx context.Context, req *http.Request, maxBody int64, w io.Writer) (*Response, error) // media downloads to temp files
func MediaHTTPClient() *http.Client // for whatsmeow, §16.5
func WhatsAppSocketHTTPClient(timeout time.Duration) *http.Client // for whatsmeow's websockets, §12.5
```

- Transport: `Proxy: nil` (TS `proxy: false`); `DialContext` = the safe dialer; `ForceAttemptHTTP2: true`; `TLSHandshakeTimeout` 10 s; `ResponseHeaderTimeout` 15 s; `MaxIdleConnsPerHost` 4; `IdleConnTimeout` 90 s.
- `CheckRedirect` returns `http.ErrUseLastResponse`: redirects are **never followed** (TS `maxRedirects: 0`). The 3xx response is returned to the caller, who treats it as a failure. Exception: `MediaHTTPClient` follows up to 3 redirects, each re-checked by the dialer.
- `WhatsAppSocketHTTPClient` follows none of these rules, because whatsmeow's address is fixed. It is what whatsmeow uses by default, a clone of `http.DefaultTransport` with the proxy from the environment, plus a `Timeout`. `coder/websocket` applies that only until the socket is open.
- Per request (TS request interceptor):
  1. `ValidateURL(req.URL)`.
  2. Reject the headers `Host`, `Connection`, `Content-Length`, `Transfer-Encoding`, `Proxy-Authorization` and `Upgrade` when the caller set them, with error `Outbound transport headers cannot be overridden`. Webhook header validation (§17.2) already prevents this; this is the second line.
  3. Acquire the limiter: `Outbound` (16, non-blocking → 429 `RATE_LIMITED` "Resource capacity exceeded; retry later") by default, `WebhookDelivery` (16, blocking) for the dispatcher, or `AI` (16, waits up to 20 s) for AI providers.
  4. Apply a **total** deadline of 15 s covering DNS, connect, TLS, headers and body (TS `AbortSignal.timeout(15000)`). The media client has no fixed deadline: whatsmeow passes its own context. AI providers get 60 s, also for the first byte (`HeaderTimeout`).
- Response bodies are read through `io.LimitReader(body, maxBody+1)`. Over the limit → `ErrBodyTooLarge` (callers decide: link previews give up, media sources → 413, webhooks keep the status). Limits: media sources `MediaMaxFileSizeBytes`, link previews 1 MiB, webhooks 64 KiB, geocoding 1 MiB, display pictures `MediaMaxFileSizeBytes`.
- Request bodies are capped at `MediaRequestBodyBytes` (TS `maxBodyLength`).
- Errors carry no URL query strings into logs: log the URL with the query removed and media URLs replaced by `[media URL]` (§23).

### 18.4 Schemas used by request validation

- **`OutboundURL`** (TS `OutboundUrlSchema`): string ≤ 2048, a valid absolute URL (zod `z.url()` message `Invalid URL`), then `ValidateURL` must pass (message `Outbound destination is not permitted`).
- **`MediaSource`** (TS `MediaSourceSchema`): string with length 1..`MediaMaxBase64Chars + 1024`. Strip the prefix `^data:[\w.+/-]+;base64,`. If the rest has a length that is a multiple of 4 and matches `^[A-Za-z0-9+/]+={0,2}$`, it is base64: the decoded size `len/4×3 − padding` must be ≤ `MediaMaxFileSizeBytes`. Otherwise it must pass `OutboundURL`. Failure message: `Expected base64 media or a permitted HTTP/HTTPS URL`. A base64-looking value that is too large fails here; it never falls back to the URL branch.

### 18.5 Users of the client

| Caller | Method, limit and notes |
|---|---|
| Webhooks (§17.4) | POST JSON; 64 KiB response limit; blocking `WebhookDelivery` limiter |
| Media URL sources (§15.7) | GET; `MediaMaxFileSizeBytes`; 404 → "Could not fetch file from URL" |
| Link preview (§15.3) | GET; 1 MiB; any failure → no preview |
| Geocoding (§15.9) | GET `https://nominatim.openstreetmap.org/search`; 1 MiB; generic `User-Agent: zappaz/<version>` and **no** personal data in any header or parameter |
| AI providers (§9.9) | POST JSON, or a form with a recording; 1 MiB for the answer; 60 s; own `AI` limiter |
| Display picture download (§12.15) | GET the WhatsApp CDN URL returned by `GetProfilePictureInfo`; `MediaMaxFileSizeBytes`; non-2xx → treat as not found |
| Display picture upload source (§12.15) | URL sources as for media |
| whatsmeow media (§16.5) | `MediaHTTPClient()`; no limiter (the media-processing semaphore already bounds downloads) |

### 18.6 Testing hook

`Options{AllowPrivate: true}` lets tests point the client at `httptest` servers on loopback. It must **only** be reachable from `_test.go` files and the `internal/testutil` package: no env variable, flag or config key may turn it on. Add a test that builds the production wiring (`app.New`) and asserts the client refuses `127.0.0.1`.

### 18.7 Tests

- Table tests for every blocked IPv4 and IPv6 range plus edge addresses: first and last of each range, `::ffff:127.0.0.1`, `64:ff9b::1`, a public v4 and a public v6.
- `ValidateURL`: schemes, user info, IP literals, bracketed IPv6, malformed URLs.
- Dialer with a fake resolver: mixed public/private answers rejected; family filtering; the dial goes to the resolved IP (assert with a listener on a test-only allowed address).
- Client: redirect not followed, 15 s total deadline (use a 100 ms deadline injected in tests), body limit, forbidden header, limiter full → 429, blocking limiter waits.
- `MediaSource`: data URL prefix, padding, oversize base64 rejected without URL fallback, URL branch.
## 19. REST API inventory

This is the complete route table. Paths, methods and guard order are copied from TS (`server/src/app.ts` mounts plus every `modules/*/route.ts`), extracted mechanically and checked by hand. **The OpenAPI document `docs/reference/zappaz-lite-openapi.json` is the contract** for request and response schemas. Its text is not: descriptions are in English (§21.2). Section references point to the behaviour.

Guard abbreviations (each is a chi middleware from §8.9 and §9.6, applied **in the order written**):

| Abbreviation | Middleware |
|---|---|
| `Rate` | rate limiter (§8.9) |
| `Auth` | `Authenticate` |
| `Role(u,a)` / `Role(a)` | `RequireRole("USER","ADMIN")` / `RequireRole("ADMIN")` |
| `Sess` | `RequireSession` |
| `SAuth` | `RequireSessionAuth` |
| `En` | `RequireEnabledSession` |
| `Conn` | `RequireConnectedSession` |
| `Body(n)` | a route body limit of `n` bytes on top of the global one (§8.5), answering 413 with the message given in the row |

Stacks used repeatedly: **`chatGuards`** = `Rate > Sess > SAuth`; **`waGuards`** (TS `sessionMiddlewares`) = `Rate > Sess > SAuth > En > Conn`; **`hookGuards`** (TS `webhookMiddlewares`) = `Rate > Sess > SAuth > En`.

### 19.1 Platform

| Method | Path | Guards | Section |
|---|---|---|---|
| GET | `/health` | none | §8.11 (`{ok:true}`) |
| ALL | `/api/auth/*` | `Body(16 KiB)` (global rule) | §9.4 |
| POST | `/api/oauth/token` | `Rate`, `Body(16 KiB)` (global rule) | §9.8 |
| GET | `/api/mcp/download/{token}` | `Rate`; the token is the credential | §20.3 |
| GET | `/.well-known/oauth-protected-resource`, `/.well-known/oauth-protected-resource/mcp`, `/.well-known/oauth-authorization-server` | none | §9.8 |
| GET | `/api/ws` | its own handshake checks | §11 |
| GET, POST, DELETE | `/mcp` | MCP host check > MCP origin check > `Rate` > `RequireMcpAccess` | §20 |
| PUT | `/api/mcp/upload/{token}` | `Rate`; the token is the credential | §20.3 |
| GET, POST | `/api/ai/connections` | `Rate > Auth > Role(u,a) > Login`, `Body(16 KiB)` (global rule) | §9.9 |
| PATCH, DELETE | `/api/ai/connections/{connectionId}` | as above | §9.9 |
| POST | `/api/ai/connections/{connectionId}/test` | as above | §9.9 |
| POST | `/api/ai/openrouter/start`, `/api/ai/openrouter/finish` | as above | §9.9 |
| GET, PATCH | `/api/ai/session/{sessionId}/conversations/{conversationId}/settings` | `Rate > Sess > SAuth > Login`, `Body(16 KiB)` (global rule) | §9.10 |
| POST | `/api/ai/session/{sessionId}/conversations/{conversationId}/translations` | as above | §9.10 |
| POST | `/api/ai/session/{sessionId}/conversations/{conversationId}/draft` | as above | §9.10 |
| POST | `/api/ai/session/{sessionId}/conversations/{conversationId}/suggested-language` | as above | §9.10 |
| POST | `/api/ai/session/{sessionId}/conversations/{conversationId}/originals` | as above | §9.10 |
| PUT | `/api/ai/session/{sessionId}/conversations/{conversationId}/originals/{messageId}` | as above | §9.10 |
| POST | `/api/ai/session/{sessionId}/conversations/{conversationId}/transcripts`, `/transcripts/{messageId}` | as above | §9.10 |
| GET | `/docs`, `/openapi.json` | `Auth > Role(u,a)` | §21 |
| GET | `/api/v1/media/limits` | `Rate > Auth > Role(u,a)` | §16.5 |
| GET | `/*` (SPA) | none | §8.10 |

### 19.2 Sessions

| Method | Path | Guards | Section |
|---|---|---|---|
| GET | `/admin/session` | `Auth > Role(a)` | §14.10 list |
| POST | `/admin/session` | `Auth > Role(a)` | §14.10 create |
| GET | `/admin/session/{sessionId}` | `Auth > Role(a)` | §14.10 get |
| PUT | `/admin/session/{sessionId}` | `Rate > Auth > Role(a) > Sess` | §14.10 update |
| DELETE | `/admin/session/{sessionId}/remove` | `Rate > Auth > Role(a) > Sess` | §14.10 remove |
| PUT | `/admin/session/{sessionId}/archive` | `Auth > Role(a)` | §14.10 archive |
| PUT | `/admin/session/{sessionId}/un-archive` | `Auth > Role(a)` | §14.10 un-archive |
| GET | `/api/v1/session` | `Auth > Role(u,a)` | §14.10 list |
| POST | `/api/v1/session` | `Auth > Role(u,a)` | §14.10 create |
| GET | `/api/v1/session/{sessionId}` | `Rate > Sess > SAuth` | §14.10 get |
| PUT | `/api/v1/session/{sessionId}` | `Rate > Auth > Role(u,a) > Sess > SAuth` | §14.10 update |
| DELETE | `/api/v1/session/{sessionId}/remove` | `Rate > Auth > Role(u,a) > Sess > SAuth` | §14.10 remove |
| POST | `/api/v1/session/{sessionId}/connect` | `Rate > Sess > SAuth > En` | §14.10 connect |
| PUT | `/api/v1/session/{sessionId}/logout` | `Rate > Sess > SAuth > En` | §14.10 logout |
| GET | `/admin/session/{sessionId}/send-message-history` | `Auth > Role(a)` | §14.10 send history |
| GET | `/api/v1/session/{sessionId}/send-message-history` | `Rate > Auth > Role(u,a) > Sess > SAuth` | §14.10 send history |

### 19.3 Webhooks

| Method | Path | Guards | Section |
|---|---|---|---|
| GET, POST | `/admin/webhook` | `Auth > Role(a)` | §17.7 |
| PUT, DELETE | `/admin/webhook/{webhookId}` | `Auth > Role(a)` | §17.7 |
| GET, POST | `/api/v1/session/{sessionId}/webhook` | `hookGuards` | §17.5 |
| GET, PUT, DELETE | `/api/v1/session/{sessionId}/webhook/{webhookId}` | `hookGuards` | §17.5 |
| GET | `/api/v1/session/{sessionId}/webhook/{webhookId}/logs` | `hookGuards` | §17.5 |
| GET | `/api/v1/session/{sessionId}/webhook/{webhookId}/logs/{logId}` | `hookGuards` | §17.5 |
| POST | `/api/v1/session/{sessionId}/webhook/{webhookId}/logs/{logId}/retry` | `hookGuards` | §17.5 |

### 19.4 WhatsApp messages (integration API)

| Method | Path | Guards | Section |
|---|---|---|---|
| GET | `/api/v1/session/{sessionId}/messages` | `chatGuards` (TS `queryGuards`) | §14.7 API messages |
| GET | `/api/v1/session/{sessionId}/messages/{messageId}` | `chatGuards` | §14.7 API message by WhatsApp id |
| POST | `/api/v1/session/{sessionId}/message/text` | `waGuards` | §15.2, §15.3 |
| POST | `/api/v1/session/{sessionId}/message/image` | `waGuards` | §15.7 |
| POST | `/api/v1/session/{sessionId}/message/video` | `waGuards` | §15.7 |
| POST | `/api/v1/session/{sessionId}/message/audio` | `waGuards` | §15.7 |
| POST | `/api/v1/session/{sessionId}/message/document` | `waGuards` | §15.7 |
| POST | `/api/v1/session/{sessionId}/message/contact` | `waGuards` | §15.9 |
| POST | `/api/v1/session/{sessionId}/message/location` | `waGuards` | §15.9 |
| PATCH | `/api/v1/session/{sessionId}/message/{messageId}` | `waGuards > Body(512 KiB)` | §15.6 |
| DELETE | `/api/v1/session/{sessionId}/message/{messageId}` | `waGuards` | §15.6 |
| PUT | `/api/v1/session/{sessionId}/message/{messageId}/reaction` | `waGuards` | §15.6 |
| GET | `/api/v1/session/{sessionId}/message/{messageId}/media/base64` | `chatGuards` | §16.5 |
| GET | `/api/v1/session/{sessionId}/message/{messageId}/media/binary` | `chatGuards` | §16.5, §16.9 |

Note the singular `message/` for actions and the plural `messages/` for queries (TS).

### 19.5 WhatsApp actions, groups and privacy

All use `waGuards`, except `GET …/group/{jid}/messages`: it reads only the database (§14.7), so it uses `chatGuards` and works while the session is disabled or disconnected. Behaviour and response bodies of the others are in §12.15. Request schemas come from TS `modules/whatsapp-actions/schema.ts`, `whatsapp-groups/schema.ts` and `whatsapp-privacy/schema.ts` (and the OpenAPI document).

| Method | Path |
|---|---|
| GET, PUT | `/api/v1/session/{sessionId}/display-picture` (GET query `identifier`; PUT body `{identifier, source}`) |
| PUT | `/api/v1/session/{sessionId}/update-profile-status` |
| PUT | `/api/v1/session/{sessionId}/update-profile-name` |
| GET | `/api/v1/session/{sessionId}/is-on-whatsapp/{jid}` |
| GET | `/api/v1/session/{sessionId}/get-about/{jid}` |
| PUT | `/api/v1/session/{sessionId}/block-contact/{jid}` |
| PUT | `/api/v1/session/{sessionId}/unblock-contact/{jid}` |
| GET, POST | `/api/v1/session/{sessionId}/group` |
| PUT | `/api/v1/session/{sessionId}/group/{jid}` |
| GET | `/api/v1/session/{sessionId}/group/{jid}/messages` (`chatGuards`) |
| POST | `/api/v1/session/{sessionId}/group/{jid}/send-invite` |
| POST | `/api/v1/session/{sessionId}/group/{jid}/add`, `/remove`, `/promote`, `/demote` |
| POST | `/api/v1/session/{sessionId}/group/{jid}/invite-code` |
| POST | `/api/v1/session/{sessionId}/group/{jid}/invite-code-revoke` |
| POST | `/api/v1/session/{sessionId}/group/{jid}/leave` |
| GET | `/api/v1/session/{sessionId}/privacy` |
| PUT | `/api/v1/session/{sessionId}/privacy/last-seen`, `/online`, `/profile-picture`, `/status`, `/read-receipts`, `/groups-add`, `/default-disappearing-mode` |

Every `{jid}` and `identifier` goes through `jidutil.CreateJID` (§12.14) exactly where TS called `JidCreator.createJid`. The `{jid}` of `/messages` does not: it must already be a group JID. Port each controller's call site instead of applying it globally: a few TS paths pass the value through unchanged.

### 19.6 Chat UI

All use `chatGuards`. Behaviour is in §14.7 and §14.8, sends in §15.

| Method | Path | Notes |
|---|---|---|
| GET | `/api/v1/session/{sessionId}/library` | §14.7 |
| GET, POST | `/api/v1/session/{sessionId}/contacts` | §14.7, §14.8 |
| PUT, PATCH, DELETE | `/api/v1/session/{sessionId}/contacts/{contactId}` | §14.8 |
| POST | `/api/v1/session/{sessionId}/contacts/{contactId}/avatar` | §14.8 |
| GET, POST | `/api/v1/session/{sessionId}/conversation-labels` | §14.8 |
| PATCH, DELETE | `/api/v1/session/{sessionId}/conversation-labels/{labelId}` | §14.8 |
| PUT | `/api/v1/session/{sessionId}/conversations/{conversationId}/labels` | §14.8 |
| GET, POST | `/api/v1/session/{sessionId}/conversations` | §14.7, §14.8 |
| GET, DELETE | `/api/v1/session/{sessionId}/conversations/{conversationId}` | §14.7, §14.4 |
| POST | `/api/v1/session/{sessionId}/conversations/{conversationId}/read` | §14.3 |
| PATCH | `/api/v1/session/{sessionId}/conversations/{conversationId}/read-state` | §14.3 |
| GET | `/api/v1/session/{sessionId}/conversations/{conversationId}/members` | §14.7 |
| GET | `/api/v1/session/{sessionId}/conversations/{conversationId}/messages` | §14.7 |
| POST | `…/conversations/{conversationId}/messages/older` | §12.10 |
| POST | `…/conversations/{conversationId}/messages/text` | `Body(32,768)` "Request body is too large"; §15.8 |
| POST | `…/conversations/{conversationId}/messages/media` | `Body(MediaMultipartBodyBytes)` "Upload body is too large"; §15.8 |
| GET | `…/conversations/{conversationId}/messages/{messageRecordId}` | §14.7 |
| PATCH | `…/conversations/{conversationId}/messages/{messageRecordId}` | `Body(512 KiB)`; §15.6 |
| DELETE | `…/conversations/{conversationId}/messages/{messageRecordId}` | §15.6 |
| GET | `…/conversations/{conversationId}/media` | §14.7 |
| GET | `…/conversations/{conversationId}/media/{mediaId}/content` | §16.5, §16.9 |
| GET, POST | `/api/v1/session/{sessionId}/quick-messages` | §14.8 |
| PATCH, DELETE | `/api/v1/session/{sessionId}/quick-messages/{quickMessageId}` | §14.8 |

### 19.7 Router rules

- Build the whole table in one place: `internal/httpapi/routes.go`, with a short line per route.
- **Route body limits.** Body limits from the `Body(n)` column use their own 413 messages; the edit routes use the default message "Request body exceeds the configured request limit".
- **Static and parameter segments.** chi tries a static segment (`messages/text`) before a parameter (`messages/{messageRecordId}`). When the method does not match the static route, it falls back to the parameter route, as Hono did. Add a router test: `GET …/messages/text` reaches the get-message handler, which answers 404 because `text` is not a UUID; `POST …/messages/{uuid}` answers 404 `ROUTE_NOT_FOUND`.
- **Unknown routes.** An unknown path, or a known path with an unknown method, answers 404 `ROUTE_NOT_FOUND` (§8.2), never 405.
- **Inventory test.** `internal/httpapi/routes_test.go` walks the chi tree (`chi.Walk`) and compares `METHOD path` pairs with `testdata/routes.txt`. Generate that file once from this section; it must not change without a matching change here.
- **Guard order test.** For every route, an unauthenticated request with an unknown `sessionId` must give the same status as TS. Most `chatGuards` routes give 401 "Unknown session" before authentication; the `Auth`-first routes give 401 "Access denied". Port the TS guard tests from `test/**/routes*.test.ts` and `test/security/*`.
## 20. MCP server

References: TS `modules/mcp/{route,controller,schema,service}.ts`, `middleware/auth.ts#requireMcpAccess`, `@modelcontextprotocol/hono` (`hostHeaderValidation`, `originValidation`), and the captured tool lists `docs/reference/mcp-tools-user.json` (42 tools) and `docs/reference/mcp-tools-session.json` (35 tools). Package: `internal/mcpserver`, on `github.com/modelcontextprotocol/go-sdk/mcp` v1.9.0.

### 20.1 Endpoint and transport

- Route `/mcp`, every method, with the guards: host check → origin check → `Rate` → `RequireMcpAccess` (§20.2) → handler.
- Handler: `mcp.NewStreamableHTTPHandler(getServer, &mcp.StreamableHTTPOptions{Stateless: true, DisableLocalhostProtection: true})`.
  - `DisableLocalhostProtection` is on because our own host check replaces it.
  - Keep the default event-stream responses (`JSONResponse: false`): the TS server answered `text/event-stream` with `event: message` frames (see the `.raw` captures).
  - Stateless mode answers GET and DELETE with 405 and `Allow: POST`. That is acceptable: TS served no standalone stream either. Document it.
- **Batches**: before the SDK sees a POST body, read it (bounded by the global body limit) and look at the first non-whitespace byte. `[` → 400 `BAD_REQUEST` "MCP batches are not supported" in the normal JSON error format. Then restore the body for the SDK.
- `getServer(r)` builds a **new** `*mcp.Server` per request from the context stored by `RequireMcpAccess`, with `mcp.Implementation{Name: "zappaz", Version: <build version>}` (TS used `zappaz-lite` / `1.0.0`; rename, §29). It registers the preset's tools (§20.3).

**Host check** (port `validateHostHeader`). The allowed hostnames are the hostnames of `cfg.AllowedOrigins` (§6), plus `[::1]` outside production. IPv6 hostnames keep their brackets: compare `"[" + h + "]"` for IPv6 results of `url.Hostname()`, because WHATWG `URL.hostname` keeps the brackets and Go strips them.
- Missing `Host` → 403 with message `Missing Host header`.
- `http://<Host>` does not parse → `Invalid Host header: <value>`.
- Not allowed → `Invalid Host: <hostname>`.

**Origin check** (port `validateOriginHeader`). Same list.
- Missing or empty `Origin` → allowed (non-browser clients).
- Does not parse, or has an empty hostname (including the literal `null`) → `Invalid Origin header: <value>`.
- Hostname not allowed → `Invalid Origin: <hostname>`. The `scheme://*` allow-list feature is not used.
- The exact values `https://claude.ai` and `https://chatgpt.com` → allowed, for the connectors of the two websites (§29.7, entries 89 and 97). They are not in `cfg.AllowedOrigins`, so CORS and `requireTrustedOrigin` still refuse them.

Both checks answer **403** with a JSON-RPC body, not the app error format: `{"jsonrpc":"2.0","error":{"code":-32000,"message":"…"},"id":null}`.

### 20.2 `RequireMcpAccess`

Port of TS `requireMcpAccess`, with two steps added (§29.7, entries 89 and 97).

**A request without `X-Api-Key`, `x-zappaz-preset` and `x-zappaz-session-id`** needs a bearer token (§9.8), also when it has a cookie, because a proxy can add one:
- no `Authorization: Bearer` → 401 "Access denied" with `WWW-Authenticate: Bearer resource_metadata="<APP_URL>/.well-known/oauth-protected-resource/mcp"`;
- a token without access → the same, with `error="invalid_token"`;
- a database error → 500, because a 401 would make the app start a new sign-in;
- otherwise store the session and the user who connected the app, with a mark that takes the seven webhook tools out of the `session` preset. They show the secrets of the webhooks, and a webhook that a misled agent creates would keep sending messages after the app is disconnected.

**Any other request** goes through these steps, and `Authorization` has no meaning there:

0. An `X-Api-Key` header with neither `x-zappaz-preset` nor `x-zappaz-session-id` (**key alone**). A `sessionId` query parameter is refused as in step 2. Then:
   - `RequestUser`, which counts the one request; its errors are answered as they are (401, or 429 for a rate-limited key), and nil → 401 "Access denied";
   - a key that is not restricted to a session → 400 "Send x-zappaz-preset, or use an API key restricted to one session";
   - load the session of the key; missing (a key outlives its session), or not allowed by `canAccessSession` (§9.5) → 401 "Access denied".
   Store the session and the caller, as in step 4. No origin check follows, because the key is the credential even when the request has a cookie.
1. `preset := header("x-zappaz-preset")`; not `user` or `session` → 400 "Invalid MCP preset".
2. A `sessionId` query parameter → 400 "Use x-zappaz-session-id instead".
3. **user** preset:
   - an `x-zappaz-session-id` header → 400 "Session header is not allowed for user preset";
   - `RequestUser` nil → 401 "Access denied";
   - a session-scoped API key → 403 "Use the session MCP preset";
   - role not USER or ADMIN → 403 "Access denied";
   - when a `Cookie` header is present, `requireTrustedOrigin` (§9.6).
   Store the user.
4. **session** preset:
   - `sessionID := trim(header("x-zappaz-session-id"))`; empty → 400 "x-zappaz-session-id is required";
   - neither a `Cookie` nor an `X-Api-Key` header → 401 "Access denied";
   - load the session; missing, or `auth.AuthorizeSession` fails (`RequestUser`, which counts one request, then `canAccessSession`, §9.5; a rate-limited key also fails) → 401 "Access denied";
   - `Cookie` present → `requireTrustedOrigin`.
   Store the session and the caller.

The handler takes the preset from what is stored: a session → `session`, only a user → `user`, neither → 401 "Access denied". It does not read the header again, as TS did, because a key alone has none.

### 20.3 Tools

**Single source of truth.** `internal/mcpserver/tools/user.json` and `session.json` are embedded with `//go:embed`. They have the names, schemas and annotations of `docs/reference/mcp-tools-user.json` and `docs/reference/mcp-tools-session.json`, with the descriptions in English, `mentions` added to `edit_message` (§29.7, entry 79), and the tools of §29.7, entries 90 to 94, 98, 99 and 108, added. Register each entry with the low-level API, so the advertised schemas are TS's zod output apart from that text:

```go
s.AddTool(&mcp.Tool{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema /* json.RawMessage */, Annotations: t.Annotations}, handlerFor(t.Name, preset))
```

Then:
- `get_webhook_logs` carries **request-time defaults**: `startDate.default` and `endDate.default` were computed when TS built the server (Luxon `toISO()` in the server zone, e.g. `2026-11-01T00:00:00.000+00:00`). Recompute them per request: start = now − 30 days at start of day, end = end of today. Format them the same way: `yyyy-MM-dd'T'HH:mm:ss.SSSZZ`.
- The user preset's schemas end with a `sessionId` property (`{"type":"string","minLength":1,"description":"WhatsApp session ID."}`, required) and `additionalProperties: false`. That is already in the catalog; keep it as is.

**Wrapper** (port of the TS `tool()` helper; one function used by every handler):
1. Decode `req.Params.Arguments` as a JSON object (no arguments = `{}`). Rewrite every whole number in plain digits (`50.0` and `5e1` become `50`, `-0` becomes `0`): JavaScript has one number type, so TS accepts every form, and later code parses the digits or passes them on as text.
2. Resolve `sessionID`: tools that are not session-scoped (`list_sessions`, `create_session`) use none. The session preset uses its stored session. The user preset reads `sessionId` (trimmed, at least 1 character). Without a usable one the call ends here, with the problems of step 5 for all the arguments. Only then are the arguments validated before steps 3 and 4.
3. User preset with a session-scoped tool: the session must exist, and the caller must be ADMIN or its owner, else **401 "Access denied"**.
4. `connected` tools (all except the session operations of the user preset, the webhook tools, `list_conversations`, `list_messages`, `search_messages`, `get_message_media`, `create_media_download`, `transcribe_voice_message`, `list_group_messages`, `mark_conversation`, and the four tools for labels and contacts): session not enabled → "Session not enabled"; not connected → "Session not connected". These are 400s, and here they are plain error results (step 7).
5. Validate the arguments with the **same validators as the REST routes**, in strict mode (unknown keys rejected), minus `sessionId`. Default values as in the schemas: MCP pagination uses **numbers** (`page` 1..10000 default 1, `pageSize` 1..100 default 100), converted to the strings the services expect. The `page` of `get_webhooks` goes up to 9007199254740991, as in TS; a page past the end is empty.
6. Call the service. Success → `CallToolResult{Content: [TextContent{Text: json(result ?? {"status":"success"})}]}`. `json` must behave like `JSON.stringify`: `nil` maps to the default object, and the output has no HTML escaping (`SetEscapeHTML(false)`). An image result has that text first, then an `ImageContent`. A link result has that text first, then a `ResourceLink` when the client declares protocol version 2025-06-18 or later.
7. Error → `CallToolResult{IsError: true, Content: [TextContent{Text: msg}]}`. `msg` is the `*apperr.Error` message, else `Unable to complete operation`; non-AppErrors are also logged as error `MCP tool failed` with `tool`. A panic is logged as `MCP tool panic` and gives the same text, because the SDK runs tools outside the recover of the HTTP server.
   - **Invalid arguments** (an `*apperr.Error` with `Issues`): the text that TS's SDK gives, `Input validation error: Invalid arguments for tool <tool>: <path>: <message>, <path>: <message>`. For example, `Input validation error: Invalid arguments for tool send_text_message: data.number: Invalid input: expected string, received undefined, data.mentions.1: Invalid input: expected string, received number`.
     - It has the problems in the order of the schema, with the unknown keys of an object after its properties. A problem of the whole arguments object, such as `Unrecognized key: "x"`, has no path.
     - The messages are the zod ones of §8.4. A number has two more: `expected int, received number` for a fraction, and `expected number, received Infinity` for one that JavaScript cannot hold, such as `1e400`. An integer outside ±9007199254740991 also gets `Too big: expected int to be <=9007199254740991` (or `Too small`, `>=-9007199254740991`).
     - **Limits**, so that a large body cannot give a larger answer or a list of millions of problems: 20 problems, then `, and more`; 20 unknown keys in one problem, then ` and N more`; 100 UTF-16 units of the name of an unknown key or a header, then `…`. Validation stops at the 21st problem. An `anyOf` alternative counts its problems on its own, so that a full list cannot make a wrong one look right.
     - It never has the value that was sent, which can be a secret. It does have the names of unknown keys and of webhook headers.
     - The REST validators behind a tool check what its schema cannot say, such as a permitted destination or picture source. Their issues use the same text and limit, with `data.` before the path when the tool passes them `data`.
     - §29.7 entry 69 lists the differences from TS.

**Tool behaviour**:

| Tool(s) | Service call | Flags | Notes |
|---|---|---|---|
| `list_sessions` | sessions list with the user (query `archived`, `page`, `pageSize` as **strings**, like REST) | user only, not session-scoped, read-only | |
| `create_session` | sessions create `{data}` | user only, not session-scoped | |
| `get_session` | sessions get | user only, offline, read-only | |
| `update_session` | sessions update `{data}` | user only, offline | |
| `delete_session` | sessions remove | user only, offline, destructive | |
| `connect_session`, `logout_session` | sessions connect / logout | user only, offline | first check enabled → "Session not enabled" |
| `send_text_message` … `send_location_message` | §15 API sends `{data}` | connected | result = **bare** `SendResponseJSON` (§15.10), without the REST `{status, message}` wrapper |
| `create_media_upload` | `media.Uploads.Create` `{kind, size}` | connected | result `{uploadUrl, source, expiresAt}`. Below |
| `delete_message` | §15.6 API delete `{messageId}` | connected, destructive | result `deleted`; when it is null, an error result with the reason (§15.6, §29) |
| `edit_message` | §15.6 API edit `{messageId, data:{text, mentions?}}` | connected, destructive | result `MessageDTO` |
| `list_conversations` | §14.7 conversation list `{query, limit, cursor}` | offline, read-only | `query` = `q`. Without a chat for it, a phone number is searched by its digits, then by its other form (§12.14). A cursor goes on with the form that found the page. Short result, below |
| `list_messages` | §14.7 message list `{conversationId, limit, before, after}` | offline, read-only | only a listed chat (§14.2), else "Conversation not found". Short result, below |
| `search_messages` | `SearchMessages` `{query, conversationId, since, until, fromMe, limit, cursor}` | offline, read-only | `limit` 1..100, default 20. Below |
| `get_message_media` | message by its WhatsApp ID, then `media.View` `{conversationId, messageId}` | offline, read-only | the download of a file that is not stored needs a connected session (§16.5). Below |
| `create_media_download` | message by its WhatsApp ID, then `media.CreateDownload` `{conversationId, messageId}` | offline | not marked as read-only, because it makes a credential. A file that is not stored needs a connected session, as above. Below |
| `transcribe_voice_message` | message by its WhatsApp ID, then `ai.Transcribe` (§9.10) for the caller `{conversationId, messageId}` | offline | not marked as read-only, because the provider of the caller charges for it. Another type than `audio` → 400 "Only voice messages and audio messages can be transcribed, not audio that was sent as a document". Result `{messageId, description, text, note?}`. It does not wait for a turn (§9.10) |
| `fetch_older_messages` | §12.10 older messages `{conversationId}` | connected | result `{imported, hasMore}` |
| `mark_conversation` | §14.8 read state `{conversationId, read}` | offline | result = the short conversation |
| `list_labels` | §14.7 label list | offline, read-only | result `{data: [{labelId, name, description?}]}` |
| `set_conversation_labels` | §14.8 labels of a chat `{conversationId, labelIds}` | offline, destructive | replaces all; result = the short conversation |
| `list_contacts` | §14.7 contact list `{query, limit, cursor}` | offline, read-only | saved contacts only. `query` as in `list_conversations` |
| `save_contact` | §14.8 `{contactId}` or `{phoneNumber}`, `{name, email?, annotations?}` | offline, destructive | both or neither → "Send either contactId or phoneNumber"; a saved number → the 409 of the route |
| `send_reaction` | §15.6 reaction `{conversationId, messageId, emoji}` | connected, destructive | result = the short message |
| `list_groups` | groups list | connected, read-only | strip `participants` from each group |
| `get_group_participants` | groups list, find `id == groupId` | connected, read-only | missing → "Group not found"; result = participants |
| `list_group_messages` | §14.7 group messages `{groupId, limit, before, after}` | offline, read-only | `limit` is a number, 1..100, default 50; result = the REST envelope |
| `create_group`, `update_group` | §12.15 | connected | `groupId` + `data` |
| `add_participants`, `remove_participants`, `promote_participants`, `demote_participants` | §12.15 participants | connected; destructive only for remove and demote | |
| `send_group_invite_link` | §12.15 send invite | connected | |
| `update_group_picture` | display picture update with `{identifier, source}` | connected | only an empty `source` is an argument error, as in TS; `update_display_picture` checks it like REST |
| `get_display_picture`, `update_display_picture`, `update_profile_status`, `update_profile_name` | §12.15 | connected; get is read-only | |
| `is_on_whatsapp` | §12.15 | connected, read-only | result `{isOnWhatsApp}` |
| `get_about` | §12.15 | connected, read-only | |
| `block_contact` (destructive), `unblock_contact` | §12.15 | connected | |
| `get_webhooks`, `get_webhook_logs`, `get_webhook_log` | §17.5 | offline, read-only | the log result is the bare log |
| `create_webhook`, `update_webhook` | §17.5 | offline | |
| `retry_webhook_log`, `delete_webhook` | §17.5 | offline, destructive | |

**Short results of the chat tools** (`internal/app/mcp_chats.go`). `MessageDTO` has 33 fields, most of them for the web app, and claude.ai cuts a result at about 150,000 characters. So these two tools return `{data, page, boundaries}` (no `boundaries` for conversations) with their own objects, whose fields are in `docs/mcp.md`:
- `messageId` is the WhatsApp ID, and `time` is `orderAt`. An empty field is left out.
- `description` says in English what a message has besides its text. The text that the server made up for `album`, `system` and `unavailable` is left out, because the description says it from the fields. What the sender wrote is in quotation marks there, with those inside it replaced by `'`.
- The sender of a reply writes its quote, and nothing checks it. `replyTo` is left out when its ID or sender is over 128 characters.
- Control characters other than tab and line breaks become spaces: each takes six characters in JSON.
- Limits, in UTF-16 units: 65,536 for a text, 200 for the text of a last message or a quote, 1,000 for a description, 100 for a name; and 50 reactions.
- When the messages of a page are over 100,000 characters as JSON, the page is read again with the number that fits, counted from where the page starts, and at least one. The store then makes the cursors.

**Search** (`internal/chat/search.go`): the text becomes a regular expression that ignores case and the accents of the Latin letters in Portuguese and Spanish, in both Unicode forms, and takes any space for a space. It is compared with what a person reads in the message: the text, or the name and address of a location, the names of contacts, the question and options of a poll, or a document's file name and caption. Only listed chats (§14.2) and messages that were not deleted. Four searches run at once, and another one waits up to 20 seconds for its turn, then 429. The transaction turns `enable_sort` and `jit` off, because PostgreSQL cannot estimate how many messages match. Each statement ends after 10 seconds → 503 `REQUEST_TIMEOUT` "The search took too long. Search in one chat, or in a shorter time". Each result has a cursor of `list_messages` in `position`.

**Files** (`internal/media/view.go`): images and stickers, JPEG, PNG, GIF and WebP sent as documents, and documents of the types `text/*`, `application/json` and `application/xml`. An image is drawn on white, turned upright, and encoded as JPEG from 1,568 pixels down to 256 until it has at most 96,000 bytes, so that base64 stays under the limit of claude.ai. The limit is 24 megapixels, and 65,535 pixels a side as in §16.6. A text is UTF-8 or Windows-1252, up to 80,000 bytes, and the usual 65,536 characters. A file whose content does not match its type is an ordinary result with `shown: false`. Images and PDFs are prepared one at a time (§16.8). Of a PDF (`internal/media/pdf.go`, §16.6) the result has the text and `pages`; without any text, or without the tools on the server, it has `shown: false`.

**Download links** (`internal/media/downloads.go`, `internal/httpapi/download.go`): `GET /api/mcp/download/{token}` serves one file as §16.5 does, behind the rate limit and without any other credential. The token is `zappaz_dl_` and 32 random bytes in base64url, and the log sanitizer replaces it. The links are in memory, with the session, the chat and the media row, for 5 minutes and 3 `GET`s. A `GET` counts before the file is looked up. A wrong, expired or used token → 410 `NOT_FOUND`, so that a client that sees only the status can tell it from a file that is gone. The other methods are not routed, so they do not count.

**Uploads** (`internal/media/uploads.go`): the file of one send, from the machine of the agent.
- `create_media_upload` makes an `id` (UUID) and a token (`zappaz_` and 32 random bytes in base64url, so that the log sanitizer hides it in a path), both for one session, one kind and at most `size` bytes. They last 10 minutes. At most 10 for each session, and together at most 20 times `MediaMaxFileSizeBytes`, else 429.
- `PUT /api/mcp/upload/{token}` writes the body to a temp file whose name is removed at once. The type comes from the bytes (§16.3) and must fit the kind: `image/`, `video/` or `audio/`, for audio also the containers `application/ogg`, `video/mp4`, `video/webm` and `video/3gpp`, for video also `audio/mp4`, for a document anything. A refused or broken upload leaves the link usable; a complete one uses it up. Result `{status, data: {mimeType, size}}`.
- The four media send tools take `upload:<id>` as `source`, only for the same session and kind. The type is found as for base64 (§15.7), except that audio and video keep the prefix of their kind, and an unknown document is `application/octet-stream`. A send uses the file up, a failed one does not, and two at once get 409.
- The links and files are in the memory and on the disk of one server, so a restart ends them. The job `remove-uploads` (§22.2) and each new link remove the expired ones.

The session preset has the 49 tools from `send_text_message` onwards; the user preset has all 56. There are no privacy tools (TS parity).

"Offline" tools do not require a connected session, and webhook tools via MCP do not require an **enabled** session either, unlike the REST webhook routes (TS parity: MCP skipped `requireEnabledSession`).

### 20.4 Tests

- `tools/list` for both presets equals the embedded catalogs after normalizing the two `get_webhook_logs` date defaults, **and** the embedded catalogs equal `docs/reference/*` in everything but `description` text, which must be English, and the members and tools that the test lists as added.
- `RequireMcpAccess` table: every branch and message above, using cookie and API key callers, scoped keys, admin vs owner vs stranger. A key alone, also on the real route and database: a session key, a global one, an expired one, one of a deleted session, of a blocked user and of another user's session, and that a request counts once.
- Host and origin checks: allowed host with a port, `[::1]` outside production only, missing host, invalid origin, `null` origin, a disallowed origin hostname; 403 JSON-RPC body.
- Batch POST → 400. GET → 405.
- `delete_message` with the real store: an unknown id, an ambiguous id, a message of a cleared chat, a lookup failure and a failed revoke are all errors, and a retry after a failed revoke succeeds.
- The chat tools on a real database: a private chat, a group, a hidden group, search by name, number and JID, paging both ways, an unknown chat, a chat of another session, an empty page, a page that ends early, every message type in short form, and the walk from finding a chat to answering with a quote.
- Download links: from the tool to the bytes over the route, the uses also at once, the expiry, a deleted message, a file that is not stored, and that the token is not in the log. PDFs: text, pages, a cut text, a scan, a password, a damaged file, one that needs too much memory, and a server without the tools.
- Voice messages: from the credential to the provider, for a key, a key of one session, an app, an administrator in the session of somebody else and both presets, with whose key it was asked. A text that is stored, silence, and every refusal.
- Search, files, contacts, labels, read state, older messages and reactions on a real database, with their errors and a disconnected session.
- Uploads through the real route: each kind from the link to the sent message, a failed send that is repeated, a second upload and a second send, another session, a wrong kind, an expired link, a broken and a stalled body, the limits, and that the token is not in the log.
- Argument errors in both presets: a missing, mistyped or unknown argument, a nested path, an array item, two problems in one call, a rule that only the REST validators have, and every limit of the text, also inside `anyOf`. Integers in both presets: `50.0`, `5e1`, `50.5`, `1e400`, `-0` and both safe integer limits, for paging, `limit` and `delay`.
- A tool call per flag combination: offline tool on a disconnected session works; connected tool returns `isError` "Session not connected"; a user-preset call on a stranger's session returns "Access denied"; a non-AppError returns "Unable to complete operation" and logs.
- An end-to-end MCP session with the official Go client (`mcp.NewClient` + `StreamableClientTransport`) against `httptest`: initialize, list tools, call `get_webhooks`.

---

## 21. OpenAPI and the docs page

References: TS `modules/docs/{route,openapi,requests,auth-openapi,webhook-payloads}.ts`, the captured document `docs/reference/zappaz-lite-openapi.json` (OpenAPI 3.1.1, 83 paths), and the captured page `docs/reference/http-captures.md` (§"GET /docs"). Package: `internal/openapi`.

TS generated the document on every request from zod schemas through `hono-openapi`. Go does **not** generate OpenAPI from code. `internal/openapi/openapi.json` is written by hand in English and embedded in the binary. The captured TS document is Portuguese and serves only as the structural reference: a test compares the two and allows only the differences listed in §21.2.

### 21.1 Files

```
internal/openapi/
├── openapi.json       # the document: hand-edited, embedded
├── openapi.go         # //go:embed openapi.json; Document(now) []byte; handlers
├── scalar.html.tmpl   # the docs page template
├── document_test.go   # structure against the capture, English only (§21.2)
└── openapi_test.go    # placeholders, dates, the docs page
```

The comparison lives in `internal/testutil/capture` and the MCP catalogs use it too (§20.4).

### 21.2 The document and the capture

`TestDocumentMatchesCapture` reads `openapi.json` and `docs/reference/zappaz-lite-openapi.json` in step. Keys, key order (Scalar shows paths and tags in document order), array lengths and value types must match, so a path, parameter, schema, status code or `operationId` cannot change unnoticed. Members that only `openapi.json` has are listed in `contractAdditions`, and each needs a §29 entry. A value may differ only when it is one of these:

| Value | Rule |
|---|---|
| `title`, `summary`, `description` | Any English text, but not empty. |
| Tag names | The English name listed in `tagNames`. |
| Example values | The translation listed in `exampleValues`. |
| `contractChanges` in the test | Exactly the value listed there: the cookie name `zappaz.session_token`, and the six date defaults `__DEFAULT_START_DATE__` and `__DEFAULT_END_DATE__` (§21.3). |

Three more tests cover what that comparison cannot see:

- `TestDescriptionExamplesMatchCapture`: the JSON, shell and TOML examples inside `/info/description` equal the captured ones, apart from the listed translations and placeholder names.
- `TestDocumentKeepsLinkedHeading`: the heading `# How to configure MCP` stays, because the sidebar opens `/docs#description/how-to-configure-mcp`.
- `TestDocumentIsEnglish`: neither the document nor the page template has Portuguese text, and the document does not name `Zappaz Lite`, `Baileys`, `Socket.IO` or `Better Auth`.

Beyond the translation, the text differs from the capture where Go behaves differently:

- The webhook payload guide has a table of the non-message events (§17.6) and names the three that are never emitted.
- The MCP guide says that GET and DELETE on `/mcp` answer 405 (§20.1).
- The audio route explains that a voice note needs OGG/Opus (§15.7).
- The media upload limits are the placeholders `__MEDIA_MAX_MB__` and `__MEDIA_MULTIPART_MB__` (§21.3).
- Date defaults are described as computed on each request (§29.6, entry 47), and `page` and `pageSize` with their real limits, 10000 and 100.
- Logging out, archiving and disabling a session say that they delete its stored messages and media (§12.7). Deleting a chat message says that it is deleted for everyone on WhatsApp (§15.6).

If Go behaviour forces a contract change, list it in §29 first. Then change `openapi.json` and add the value to `contractChanges`. A change of shape needs a rule in the test.

### 21.3 Serving

```go
//go:embed openapi.json
var raw []byte

// Document returns the OpenAPI JSON with runtime values filled in.
func Document(now time.Time, cfg *config.Config) []byte
```

- Built once at startup: a `strings.Replacer` for the two MiB placeholders (from `cfg.MediaMaxFileSizeMB` and `cfg.MediaMaxFileSizeMB + 1`).
- Per request: replace `__DEFAULT_START_DATE__` and `__DEFAULT_END_DATE__` with the values TS showed: start = `now − 30 days` at 00:00:00.000, end = today at 23:59:59.999, both in the **server's local zone** (Luxon parity; UTC in Docker), formatted `2006-01-02T15:04:05.000-07:00` (Luxon `toISO()` prints `+00:00`, never `Z`). Use `bytes.Replace` on the raw slice; the document is about 240 KB, so this costs microseconds.
- Routes (§19.1): `GET /openapi.json` and `GET /docs`, both behind `Auth > Role(user, admin)` (TS `authMiddleware` + `requireRole(['user','admin'])`), both with `Cache-Control: private, no-store` (already guaranteed by `privateResponse`, §8.2, but set it explicitly as TS did).
- `/openapi.json` → `200`, `Content-Type: application/json`, the document bytes.
- `/docs` → `200`, `Content-Type: text/html; charset=UTF-8`, the Scalar page below. The CSP for this route is the `/docs` variant of §8.7, with the nonce from the request context.

### 21.4 The Scalar page

Reproduce the captured page (`@scalar/hono-api-reference` 0.12.17 output) with `html/template`. The configuration object must be exactly:

```js
Scalar.createApiReference('#app', {
  "_integration": "hono",          // keep: harmless, and it is what TS sent
  "content": <the OpenAPI document>,
  "showDeveloperTools": "never",
  "defaultHttpClient": {"targetKey": "shell", "clientKey": "curl"},
  "withDefaultFonts": false,
  "proxyUrl": "",                  // requests stay in the browser; credentials never pass through Scalar's proxy
  "theme": "default"
})
```

Template:

```html
<!doctype html>
<html>
  <head>
    <title>Zappaz API Documentation</title>
    <meta charset="utf-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1" />
    <meta property="csp-nonce" content="{{.Nonce}}" />
  </head>
  <body>
    <div id="app"></div>
    <script src="https://cdn.jsdelivr.net/npm/@scalar/api-reference@{{.ScalarVersion}}"{{if .SRI}} integrity="{{.SRI}}" crossorigin="anonymous"{{end}} nonce="{{.Nonce}}"></script>
    <script type="text/javascript" nonce="{{.Nonce}}">
      Scalar.createApiReference('#app', {{.Config}})
    </script>
  </body>
</html>
```

- `.Config` is a `template.JS` built with `json.Marshal` of a struct whose `Content` field is `json.RawMessage(Document(...))`. Escape `<`, `>` and `&` in that JSON (`json.Marshal` already does with `SetEscapeHTML(true)` semantics; keep it on here) so `</script>` inside a description can never close the tag.
- **Pin the Scalar bundle** (TS loaded the unpinned latest, §29): `const ScalarVersion = "1.86.1"` (the latest release when this plan was written). Compute its Subresource Integrity once on a machine with network access and commit it as `const ScalarSRI = "sha384-…"`:

  ```bash
  curl -fsSL "https://cdn.jsdelivr.net/npm/@scalar/api-reference@1.86.1" | openssl dgst -sha384 -binary | openssl base64 -A
  ```

  If you cannot fetch it, leave `ScalarSRI` empty (the template then omits `integrity`) and record that in `docs/DECISIONS.md`. Bumping the version later means updating both constants together.

### 21.5 Contract checks

The OpenAPI document is also a test oracle (§26.4):

- **Route parity.** A test walks the chi router (`chi.Walk`) and compares the set of `METHOD /path` under `/api/v1/` and `/admin/` with the document's `paths` (convert `{param}` names; ignore `HEAD` and `OPTIONS`). Every documented operation must exist and every such route must be documented. `/api/auth/*` operations in the document are checked against the §9.4 allow-list.
- **Response shapes.** For every operation that a Go integration test exercises, validate the response body against the operation's `200`/`201` schema with a small JSON-Schema subset validator in `internal/testutil/jsonschema` (types, `required`, `properties`, `additionalProperties`, `enum`, `nullable` via `type` arrays, `items`, `anyOf`/`oneOf`, `$ref` to `#/components/schemas`). About 250 lines; it only runs in tests. Do not add a JSON Schema library.
- `openapi_test.go`: `Document` replaces all four placeholders (no `__` tokens remain), the result is valid JSON, the dates have the Luxon format, and `/docs` HTML contains the nonce three times and no unescaped `</script>` inside the config.

---

## 22. Background jobs

References: TS `lib/utils.ts#runScheduledTasks` (`removeMessages`, `removeWebhookLogs`, `updateProfilePicture`), `lib/chat-retention.ts`, `lib/media-cleanup.ts#reconcileMediaFiles`, `lib/conversation-media-cleanup.ts#startConversationMediaCleanup`. Package: `internal/jobs`.

### 22.1 Scheduler

No cron library. `jobs.Scheduler` runs named jobs on goroutines owned by `internal/app`:

```go
type Job struct {
    Name     string
    Schedule Schedule                       // Hourly (at minute 0, like Bun.cron("@hourly")) or Every(d)
    RunAtStart bool
    Timeout  time.Duration                  // per run
    Run      func(ctx context.Context) error
}
func (s *Scheduler) Add(j Job)
func (s *Scheduler) Start(ctx context.Context)
func (s *Scheduler) Stop()                   // cancel and wait (bounded by the shutdown deadline, §8.12)
```

- `Hourly` computes the next top of the hour in the **server's local zone** with `time.Now().Truncate(time.Hour).Add(time.Hour)` (`Truncate` on hours is zone-safe for whole-hour offsets; Docker runs in UTC) and sleeps with a `time.Timer`. `Every(d)` uses a `time.Ticker`.
- **No overlapping runs** per job: an `atomic.Bool`. A tick that finds the previous run still active is skipped with a debug log `Job still running, skipping tick` (`job`).
- Each run: `context.WithTimeout(root, j.Timeout)`, `defer` a `recover` that logs `Job panicked` with the stack, then logs the returned error as `Job failed` (`job`, `error`) unless the job already logged it in TS words (the jobs below do).
- Jobs use `clock.Now()` (§7.1) for every timestamp they compute, so tests can drive them with a fake clock. The scheduler itself takes an injectable `now func() time.Time` and `after func(time.Duration) <-chan time.Time` for tests.

### 22.2 The jobs

| Job | Schedule | Timeout | Behaviour |
|---|---|---|---|
| `remove-messages` (TS `removeMessages`) | hourly | 50 min | If `cfg.MessageRetentionDays != nil`: `n, err := chat.PruneMessages(ctx, clock.Now().Add(-days*24h), "")` and log info `Periodical message clean up removed <n> messages at <ISO now>`. Then **always** `media.ReconcileOrphans(ctx)` (§16.7; it returns early when storage is disabled). Any error → error log `Unknown error during periodical message clean up` (`source: "removeMessages"`) and return. |
| `remove-webhook-logs` (TS `removeWebhookLogs`) | hourly; **registered only when** `cfg.WebhookLogRetentionDays != nil` | 10 min | `DELETE FROM webhook_logs WHERE created_at <= $cutoff` in batches of 10,000 ids (`WHERE id IN (SELECT id … LIMIT 10000)`) until a batch deletes fewer rows, so a large backlog never holds one huge transaction. Log info `Periodical webhook log clean up removed <n> logs at <ISO now>`. Error → `Unknown error during periodical webhook log clean up`. No realtime event (TS sent none). |
| `update-profile-picture` (TS `updateProfilePicture`) | hourly | 10 min | Load sessions with `status = 'open' AND archived = false AND enabled = true`. None → info `No sessions require profile picture update at <ISO now>`. For each with a non-null `jid`, sequentially: `engine.RefreshProfilePicture(ctx, id)` (§12.15 "refresh own profile picture"). A missing runtime → error `Session not found`; any error → error log `Error updating profile picture for session <id>` (`sessionId`) and continue. Outer failure → `Error during profile picture update`. |
| `delete-expired-auth-sessions` (new, §29) | hourly | 1 min | `DELETE FROM auth_sessions WHERE expires_at <= now()`; log debug with the count. Better Auth deleted expired sessions lazily on read; Go does both (reads already ignore expired rows, §9.5). |
| `remove-oauth` (new, §29.7 entry 95) | hourly | 10 min | Delete the codes and tokens that expired more than a minute ago, and the connections without a refresh token that is still valid (§9.8). |
| `repair-session-status` (new, §29) | every 1 min | 55 s | `engine.RepairStatus(ctx)`: store the state of each session whose row has another `status` than its runtime, and publish the change. A write that failed is not repeated otherwise, and a server from before the lock of §12.16 can write last. Does nothing on a server without the lock. Info `Corrected the stored session status` for each one. |
| `remove-uploads` (new, §29.7 entry 99) | every 1 min | 55 s | `media.Uploads.RemoveExpired()`: delete the files and links of §20.3 that are older than 10 minutes. |
| `conversation-media-cleanup` (TS `startConversationMediaCleanup`) | every 1 min, `RunAtStart` | 55 s | `media.CleanupPendingReceipts(ctx)`: the 50 oldest receipts with `files_deleted_at IS NULL` (§16.7 retry worker). Errors → `Conversation cleanup worker failed`. TS registered this before loading sessions; Go starts it right after migrations (§22.3). |

`chat.PruneMessages(ctx, cutoff, onlySessionID string) (int64, error)` is the port of `pruneChatMessages` and belongs in `internal/chat/retention.go`:

1. `SELECT DISTINCT session_id FROM wa_messages WHERE created_at <= $cutoff [AND session_id = $only]`.
2. For each session, one chat transaction (session advisory lock, §7.4): find the distinct affected `conversation_id`s; delete the old messages (cascades their media rows and receipts); then for each affected conversation recompute `last_message_id`/`last_activity_at` from the newest remaining message (`ORDER BY order_at DESC, id DESC`), recompute `unread_count` with the §14.3 rule (`from_me = false`, `liveReceived`, after the read marker), and `revision + 1`.
3. After commit, publish `ChatChange{SessionID, ConversationID, MessagesPruned: true}` for each affected conversation. The same transaction deletes the session's `wa_message_ids` rows with `cleared_at <= $cutoff`; a session that has only such rows counts in step 1.
4. Return the total deleted count.

Media **files** of pruned messages are not deleted here: their rows are gone, so they become orphans and the same job's `ReconcileOrphans` deletes them (TS order, kept). Note that `ReconcileOrphans` skips objects younger than 24 hours (§16.7), so files of messages pruned in this run disappear within the next day.

### 22.3 Start order

In `internal/app`, after migrations and before the HTTP server starts listening: start `conversation-media-cleanup` (TS ran it before `loadStoredSessions`); then `engine.Start`, which loads the sessions and leaves them connecting in the background (§12.16), or, while another server still runs them, the wait for that server, also in the background; then the HTTP server, which does not wait for WhatsApp; then the hourly jobs (TS logged `🔄 Running scheduled tasks` right after `serve`; Go logs `Running scheduled tasks` at the same point). Stop order is the reverse (§8.12).

### 22.4 Tests

- Scheduler with a fake clock: hourly alignment (a start at 10:59:30 fires at 11:00:00), no overlap (a slow run makes the next tick skip), panic recovery, `Stop` waits for the running job and cancels its context.
- `PruneMessages` against PostgreSQL: messages older than the cutoff go, newer ones stay; `last_message_id` and `unread_count` recomputed; a conversation that loses every message gets NULL `last_message_id`; events published once per affected conversation; `onlySessionID` limits the scope.
- `remove-webhook-logs` batching (insert 25,000 rows, cutoff deletes the right subset in three batches).
- `update-profile-picture` with a fake engine: only open, enabled, non-archived sessions with a JID are refreshed; one failure does not stop the others.

---

## 23. Logging and redaction

References: TS `lib/logger.ts`, `lib/log-sanitizer.ts`, `middleware/access-log.ts`, `common/http/error-handler.ts`. Package: `internal/logging`.

### 23.1 Setup

- `log/slog` only. `logging.New(cfg) *slog.Logger` builds the handler chain and `main` calls `slog.SetDefault` once. Every package logs through `slog.Default()` or a logger passed in at construction; no package creates its own handler.
- **Production** (`APP_ENV=production`): `slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})`. Keys: `time` (RFC 3339 with milliseconds, UTC), `level`, `msg`, then attributes.
- **Development and test**: `slog.NewTextHandler(os.Stderr, …)` at debug level (the TS dev setup used `pino-pretty`; plain text is enough). Tests that assert on logs use a handler that writes to a buffer, through the same redaction wrapper.
- `logging.Redacting(next slog.Handler) slog.Handler` wraps whichever handler is chosen. Every log line passes through it, including attributes added with `With` (TS `protectChildBindings`).

### 23.2 Conventions

- The message is the TS `msg` text verbatim where a TS equivalent exists (they are listed in the sections that define each behaviour). Grep TS for `logger.` and keep a checklist in the PR, as for events (§10).
- TS nested context under `extra: {source, function, …}`. Go flattens it: `slog.String("source", "WhatsappSession")`, `slog.String("function", "handleQRCodeReceived")`, `slog.String("sessionId", id)`. Log lines are not a contract; keeping `source` and `function` makes the TS-to-Go correspondence greppable.
- Errors go under the key `error` as an `error` value: `slog.Any("error", err)`. Never log a request body, a webhook payload, a message text, a raw protobuf, a QR code, a key or a token, even at debug level.
- Levels: error for failures that need attention, warn for client errors and recoverable problems, info for lifecycle events (session connected, job results), debug for noisy diagnostics. Production drops debug.
- The access log (§8.2 item 6) and the HTTP error log (§8.4) are the only per-request lines.

### 23.3 Redaction rules (port of `log-sanitizer.ts`)

`SanitizeText(s string) string`, applied to the message and to every string value, in this order:

1. PEM blocks: `(?s)-----BEGIN [^\n]*?-----.*?-----END [^-]+-----` → `[REDACTED]`.
2. `(?i)\b(?:Bearer|Basic)\s+[^\s,;"']+` → `[REDACTED]`.
3. API keys: `\bzappaz_[A-Za-z0-9_-]+`, and `\bsk-[A-Za-z0-9_-]{8,}` for those of AI providers → `[REDACTED]`.
4. URLs: `(?i)https?://[^\s<>"']+` → `<origin>/[REDACTED]`, where origin is `scheme://host[:port]` with the host lower-cased and the default port dropped (JS `new URL(v).origin`). If parsing fails or the host is empty → `[REDACTED]`.
5. `(?i)\b(password|secret|token|api[-_]?key|authorization|cookie)\s*[:=]\s*[^\s,;]+` → `$1=[REDACTED]`.
6. Truncate to 2,048 UTF-16 code units with `jsutil.TruncateUTF16` (§13.1).

`Redacting.Handle` rewrites each attribute recursively (resolve `slog.LogValuer` first; groups recurse):

- **Key check.** `normalized = lower(remove every non-[A-Za-z0-9] rune from key)`. The value is replaced by the string `[REDACTED]` when `normalized` matches `password|secret|token|apikey|authorization|cookie|credential|key$|registrationid|signalidentities|pairingcode|routinginfo|qrcode`, or is one of `body, payload, raw, rawcontent, content, data, message, stack, config, creds, qr`, or is `error`, `err` or `cause` **and** the value is a plain string. (So `sessionId` passes, `apiKey`, `x-api-key`, `qrCodeBase64` and `token` do not; `messageId` passes because only the exact key `message` is redacted.)
- **Values.** Strings → `SanitizeText`. `[]byte` → `[BINARY]`. `time.Time` → `toISOString` format (§7.1). `error` → a group `{type, code?, message}`: `type` = the Go type name of the innermost error in the `errors.Unwrap` chain (`fmt.Sprintf("%T")`, e.g. `*pgconn.PgError`), `code` = the `apperr` code or the `SQLSTATE` when present, `message` = `SanitizeText(err.Error())`. Maps and slices (from `slog.Any`) are walked with the same rules, at most 100 entries each and depth 8 (deeper → `[REDACTED]`). Structs passed through `slog.Any` are first marshalled to JSON and walked as maps; prefer explicit attributes so this path stays rare.
- The `time`, `level` and `source` (the slog source location, disabled anyway) built-ins are untouched.

**Deviation (§29):** TS logged only an error's type name and code, never its message. Go logs the sanitized message too, because Go errors carry the wrapping context (`load whatsmeow device: …`) that makes a log line actionable. The text passes through `SanitizeText`, so URLs, tokens, keys and credentials are still removed.

### 23.4 whatsmeow adapter

```go
// WhatsmeowLogger adapts slog.Default() to whatsmeow's waLog.Logger.
func WhatsmeowLogger(sessionID string) waLog.Logger
```

- Implements `Errorf`, `Warnf`, `Infof`, `Debugf` and `Sub(module string) waLog.Logger` (verified interface in `go.mau.fi/whatsmeow/util/log`). Each call formats with `fmt.Sprintf` and logs with attributes `source: "whatsmeow"`, `module: <dot-joined Sub path>` and `sessionId` (omitted when empty, for the store container).
- **Level floor**: production forwards `Errorf` only (TS `baileysLogger` level `error`). Development forwards `Warnf` and `Errorf`. `Infof` and `Debugf` are dropped in every mode; whatsmeow is very chatty and its debug output includes node dumps. Check the level before formatting, so dropped calls cost nothing.
- The formatted text still goes through `Redacting`, which removes URLs (media URLs contain auth tokens) and tokens.
- One known noisy error is expected and harmless: decrypt failures for messages sent before the device was paired. Do not suppress it; it is useful when diagnosing history sync.

### 23.5 Tests

Port `test/**/log-sanitizer*.test.ts` case by case (PEM, Bearer, `zappaz_` keys, URL origins with ports and credentials, `key=value` pairs, truncation at 2,048, every sensitive key name, nested maps, depth limit, cycles are impossible in Go so drop those cases). Add: an `error` attribute renders `{type, code, message}` with the message sanitized; `With(slog.String("apiKey", …))` child attributes are redacted; the whatsmeow adapter respects the level floor and does not call `Sprintf` for dropped levels (count calls with a `fmt.Stringer` argument).

---

## 24. Frontend migration

References: the zappaz-lite repository root (`src/`, `shared/`, `public/`, `index.html`, `vite.config.ts`, `package.json`, `bun.lock`, `tsconfig*.json`, `biome.json`, `components.json`), plus `src/atoms/realtime-{app,chat,logs}.ts`, `src/lib/auth-client.ts` and `src/services/{auth,users,api-keys}.ts`.

The React app keeps its toolchain (Bun, Vite, React 19, TanStack Query, jotai, zod) and its behaviour. Only **three files are rewritten** (the realtime client, the auth client and `toUser`), one import line changes in three atoms, and a handful of build and copy settings change. Everything else moves unchanged.

### 24.1 Move the app into `web/`

Copy (do not symlink) from the pinned zappaz-lite checkout into `web/`:

| From zappaz-lite | To zappaz-go |
|---|---|
| `src/`, `shared/`, `public/` | `web/src/`, `web/shared/`, `web/public/` |
| `index.html`, `vite.config.ts`, `tsconfig.json`, `tsconfig.app.json`, `tsconfig.node.json`, `biome.json`, `components.json` | `web/` |
| `package.json`, `bun.lock` | `web/` (then edited, §24.2) |
| `DESIGN.md` | `docs/DESIGN.md` |
| frontend tests (§24.8) | `web/test/` |

Do **not** copy `server/`, `docker/`, `test/` wholesale, `.env*`, `node_modules/`, `dist/`, `storage/`, or the TS root `AGENTS.md` (zappaz-go has its own, §2.3). Keep the `AGENTS.md` files inside `src/**` (guidance for the frontend) and update them as §24.7 says.

`shared/whatsapp-format.ts` stays in `web/shared/` for the frontend, and the edit-message schema moves into `web/src/services/chat.ts`, its only frontend user. Their server-side uses are ported to Go: the edit-message schema in §15.6 and `hasWhatsAppLink` in §13.10.

Remove the one server import in the frontend: `src/lib/auth-client.ts` imported `type { auth } from '../../server/src/lib/auth'` (gone with §24.4). After the move, `grep -rn "server/" web/src web/shared` must print nothing.

### 24.2 `web/package.json`

- `"name": "zappaz-web"`, keep `"private": true`, `"type": "module"`, `packageManager: "bun@1.5.0"` (CI reads it, so it must match the Dockerfile), and the version.
- **Scripts**: keep `dev` → `vite`, `build` → `tsc -b && vite build`, `preview`, `test` → `bun test ./test`, `lint` → `biome lint src shared vite.config.ts`, `format` → `biome format --write src shared vite.config.ts`, `check` → `biome check --write src shared vite.config.ts && tsc -b`. Delete every `dev:backend`, `build:backend`, `start`, `db:*`, `docker:*` and `check:backend` script: the Makefile owns those now (§25.2).
- **Remove these dependencies** (server-only in TS; none is imported by `src/` or `shared/`): `@aws-sdk/client-s3`, `@aws-sdk/s3-request-presigner`, `@better-auth/api-key`, `@better-auth/prisma-adapter`, `@hapi/boom`, `@hono/node-server`, `@isaacs/ttlcache`, `@modelcontextprotocol/hono`, `@modelcontextprotocol/server`, `@prisma/adapter-pg`, `@prisma/client`, `@scalar/hono-api-reference`, `@socket.io/bun-engine`, `baileys`, `better-auth`, `dotenv`, `file-type`, `flydrive`, `hono`, `hono-openapi`, `hono-rate-limiter`, `jsonwebtoken`, `link-preview-js`, `lodash`, `mime`, `pg`, `pino`, `qrcode`, `sharp`, `socket.io`, `socket.io-client`, `uuid`, `validator`; and the dev dependencies `@faker-js/faker`, `@types/cli-progress`, `@types/jsonwebtoken`, `@types/lodash`, `@types/pg`, `@types/qrcode`, `@types/uuid`, `@types/validator`, `ansi-colors`, `cli-progress`, `pino-pretty`, `prisma`.
- Keep everything else, including `axios` and `luxon` (used by `src/`), `@types/luxon`, `@types/node` (Vite config), `@types/bun` (tests), and the CSS-only packages (`tailwindcss`, `tw-animate-css`, `@fontsource-variable/geist`, `@tailwindcss/typography`).
- Run `bun install` to refresh `bun.lock`. Then `bun run build` and `bun test ./test` must pass. If a removed package turns out to be imported somewhere, put it back and note it in the PR.

### 24.3 `web/src/lib/realtime-socket.ts` (replaces `socket.io-client`)

A ~250-line class that speaks the §11.1 protocol and exposes exactly the subset of the `socket.io-client` v4 API the frontend uses, with the same names, so the three atoms change only their import line:

```ts
// before: import { io, type Socket } from 'socket.io-client'
import { io, type Socket } from '@/lib/realtime-socket'
```

**Surface** (everything the frontend touches; grep `socket\.` in `src/atoms` to confirm nothing else is used):

```ts
export interface SocketOptions { path?: string; transports?: string[]; withCredentials?: boolean; autoConnect?: boolean }
export function io(url: string, options?: SocketOptions): Socket

export class Socket {
  id: string | undefined            // set from the server's "open" frame
  connected: boolean
  readonly io: Manager               // only .on/.off('reconnect_attempt', fn(attempt: number))
  connect(): this                    // also used to reconnect after a server disconnect
  disconnect(): this
  on(event: string, fn: (...args: any[]) => void): this
  off(event: string, fn?: (...args: any[]) => void): this
  removeAllListeners(event?: string): this
  emit(event: string, data: unknown, ack?: (response: unknown) => void): this
  timeout(ms: number): {
    emit(event: string, data: unknown, ack: (err: Error | null, response?: unknown) => void): void
    emitWithAck(event: string, data: unknown): Promise<unknown>
  }
}
```

**Behaviour** (Socket.IO v4 semantics that the atoms rely on):

| Situation | What the class does |
|---|---|
| `io(url, {path:'/api/ws', autoConnect:false})` | Store the target `ws(s)://<host of url><path>` (`http:`→`ws:`, `https:`→`wss:`). `transports` and `withCredentials` are accepted and ignored (a same-origin WebSocket sends cookies by itself). `autoConnect` defaults to `true` like Socket.IO. |
| `connect()` | No-op when connected or a connection attempt is open. Otherwise cancel any pending reconnect timer and open a `WebSocket`. |
| server frame `{"t":"open","id"}` | `id = id`, `connected = true`, flush the send buffer, then emit `connect`. |
| server frame `{"t":"connect_error","data"}` | Emit `connect_error` with `Object.assign(new Error(data.message), {data})`. **Do not** auto-reconnect (Socket.IO does not retry after a middleware error; the atoms decide: `UNAUTHORIZED` blocks, `RATE_LIMITED` retries on their own timer). |
| WebSocket fails or closes **before** `open` without a `connect_error` frame (server down, network) | Emit `connect_error` with `new Error('websocket error')` and schedule a reconnect (below). |
| close **after** `open` | `connected = false`, `id = undefined`; reject pending timed acks with `new Error('socket has been disconnected')` and drop plain acks; emit `disconnect` with a reason: code `4000` → `'io server disconnect'` (no auto-reconnect), code `4408` or a missed heartbeat → `'ping timeout'`, `disconnect()` by the app → `'io client disconnect'` (no auto-reconnect), anything else, including `1001` → `'transport close'`. Auto-reconnect for every reason except the two marked. |
| reconnect schedule (Socket.IO Manager defaults) | Attempt `n` (from 1) waits `min(1000·2^(n−1), 5000)` ms with ±50% jitter, then emits `reconnect_attempt` on `socket.io` with `n` and connects. Unlimited attempts. Reset `n` after a successful `open`. |
| `{"t":"ping"}` | Reply `{"t":"pong"}`. If no ping arrives for 25 s (15 s interval + 10 s grace, §11.1) while connected, close the WebSocket and treat it as `'ping timeout'`. |
| `emit(event, data, ack?)` | When connected, send `{"t":"emit","event","data","ack"?}` with a per-socket increasing ack id when `ack` is given. When not connected, push to a send buffer (Socket.IO default) and flush it in order on the next `open`. |
| `timeout(ms).emit(event, data, cb)` | Like `emit` with an ack, plus a timer: after `ms` without an ack call `cb(new Error('operation has timed out'))`; an ack calls `cb(null, data)`; whichever comes first wins and the other is ignored. |
| `timeout(ms).emitWithAck(event, data)` | Promise form of the above: resolves with the ack data or rejects with the error. |
| server frame `{"t":"ack","ack","data"}` | Call and remove the matching ack callback; unknown ids are ignored. |
| server frame `{"t":"event","event","data"}` | Emit `event` to listeners with `data` as the single argument. Never emit an incoming event whose name is reserved (`connect`, `connect_error`, `disconnect`). |
| malformed frame or unknown `t` | Ignore it (log with `console.debug` in development builds only). |
| `disconnect()` | Cancel the reconnect timer, clear the send buffer, close with code `1000`, and run the "close after open" path with reason `'io client disconnect'` if it was connected. |
| `removeAllListeners(event?)` | Remove socket listeners (not the manager's). |

Listener errors must not break the socket: call each listener in a `try/catch` and report with `queueMicrotask(() => { throw err })`, which is what an `EventEmitter` user would see.

**Tests** (`web/test/realtime/realtime-socket.test.ts`, no browser): install a fake `WebSocket` class on `globalThis` that records sent frames and lets the test deliver frames and closes. Cover every row of the table above, including buffered emits flushed before the `connect` listener runs, ack timeout racing a late ack, jitter bounds (inject `Math.random`), and no reconnect after `4000`, after a `connect_error` frame and after `disconnect()`.

**Existing frontend tests** mock the transport with `mock.module('socket.io-client', () => ({ io: () => fakeSocket }))`. Change only the module specifier to the new file, relative to the fixture (for example `mock.module('../../src/lib/realtime-socket.ts', …)`); the fake sockets already implement the subset above.

### 24.4 `web/src/lib/auth-client.ts` (replaces the Better Auth client)

The services call `authClient.<method>(...)` and pass the result to `unwrapAuthResult`. Keep that shape so `src/services/{auth,users,api-keys}.ts` do not change at all:

```ts
type AuthError = { message?: string; status: number; code?: string }
type AuthResult<T> = { data: T | null; error: AuthError | null }
type FetchOptions = { fetchOptions?: { signal?: AbortSignal } }

async function call<T>(method: 'GET' | 'POST', path: string, init: {
  body?: unknown; query?: Record<string, string | number | undefined>; signal?: AbortSignal
} = {}): Promise<AuthResult<T>>
```

- `fetch('/api/auth' + path + queryString, { method, credentials: 'same-origin', signal, headers: body === undefined ? undefined : {'Content-Type': 'application/json'}, body: body === undefined ? undefined : JSON.stringify(body) })`. Omit `undefined` query values.
- Read the body as text. Empty → `null`; otherwise `JSON.parse`. A parse failure on a 2xx is an error result with the HTTP status.
- 2xx → `{data: parsed, error: null}` (`GET /get-session` legitimately returns `null`; `unwrapAuthResult` turns that into a 401 `UNAUTHORIZED`). Non-2xx → `{data: null, error}` with the same `ApiError` as the HTTP client, which holds the `status`, `code` and `message` of the body.
- Network failures and aborts **throw** (TanStack Query needs the `AbortError` to cancel cleanly). This matches the old client for aborts.
- Dates stay ISO strings. Better Auth's client turned them into `Date` objects; the only consumer that needed `Date` is `toUser`, fixed below. `dateLabel` in the API keys table already accepts strings.

```ts
export const authClient = {
  getSession: (o?: FetchOptions) => call<{ session: unknown; user: unknown } | null>('GET', '/get-session', { signal: o?.fetchOptions?.signal }),
  signIn: { email: (b: { email: string; password: string }) => call('POST', '/sign-in/email', { body: b }) },
  signOut: () => call('POST', '/sign-out'),
  updateUser: (b: Record<string, unknown>) => call('POST', '/update-user', { body: b }),
  changeEmail: (b: { newEmail: string }) => call('POST', '/change-email', { body: b }),
  changePassword: (b: { currentPassword: string; newPassword: string; revokeOtherSessions?: boolean }) => call('POST', '/change-password', { body: b }),
  apiKey: {
    list: (o: { query?: Record<string, string>; fetchOptions?: { signal?: AbortSignal } }) => call('GET', '/api-key/list', { query: o.query, signal: o.fetchOptions?.signal }),
    create: (b: unknown) => call('POST', '/api-key/create', { body: b }),
    delete: (b: { keyId: string }) => call('POST', '/api-key/delete', { body: b }),
  },
  admin: {
    listUsers: (o: { query?: Record<string, string | number | undefined>; fetchOptions?: { signal?: AbortSignal } }) => call('GET', '/admin/list-users', { query: o.query, signal: o.fetchOptions?.signal }),
    createUser: (b: unknown) => call('POST', '/admin/create-user', { body: b }),
    updateUser: (b: unknown) => call('POST', '/admin/update-user', { body: b }),
    setUserPassword: (b: { userId: string; newPassword: string }) => call('POST', '/admin/set-user-password', { body: b }),
    setRole: (b: { userId: string; role: 'USER' | 'ADMIN' }) => call('POST', '/admin/set-role', { body: b }),
    removeUser: (b: { userId: string }) => call('POST', '/admin/remove-user', { body: b }),
  },
}
```

Give each method a precise result type taken from the §9.4 response shapes (for example `call<{ users: AuthUser[]; total: number; limit?: number; offset?: number }>`), so the services keep type-checking without `inferAdditionalFields`.

`toUser`: change `createdAt: z.date()` to `createdAt: z.coerce.date()`; everything else in `toUser` and `unwrapAuthResult` stays.

`POST /sign-out` sends no body. Because the request carries the session cookie, the browser adds an `Origin` header to the `fetch` POST, which passes the §9.4 origin check.

**Tests** (`web/test/account/auth-client.test.ts`): stub `globalThis.fetch` and check method, URL, query string, body and `credentials` for every method; success, JSON error, empty error body, `null` session, abort propagation.

### 24.5 Build and dev integration

- `web/vite.config.ts`: add `build: { outDir: '../internal/web/dist', emptyOutDir: true }`. The dev server proxy block stays as is: it already forwards `/api` (with `ws: true` for `/api/ws`), `/admin`, `/mcp`, `/health`, `/docs` and `/openapi.json` to `http://localhost:3001`, where the Go server listens in development.
- Vite's `emptyOutDir` deletes `internal/web/dist/.gitkeep`. The `make web-build` target recreates it after the build (§25.2). `.gitignore` ignores `internal/web/dist/*` except `.gitkeep`.
- **Product name** (§29): `index.html` `<title>Zappaz Lite</title>` → `<title>Zappaz</title>`; `public/offline.html` `Sem conexão · Zappaz Lite` → `Sem conexão · Zappaz`; the PWA manifest `name: 'Zappaz Lite'` → `'Zappaz'` (`short_name` is already `Zappaz`).
- Nothing else in `vite.config.ts` changes: the PWA `runtimeCaching` rules already treat `/api`, `/admin`, `/mcp`, `/health` and `/docs` as network-only, which matches the Go routes.

### 24.6 Development workflow

Two processes, as in TS:

1. `make dev-db` (PostgreSQL 17 in Docker, §25.4) once.
2. `make dev` runs the Go server on `:3001` (with `APP_ENV=development`, `.env` loaded, §6.1) and `bun run dev` in `web/` on `:5173`. Open `http://localhost:5173`. `APP_URL` defaults to `http://localhost:5173`, and §6.3's development origin list allows both ports.

For a production-like run on one port: `make build && ./bin/zappaz` and open `http://localhost:3001`.

### 24.7 Documentation in pt-BR (language superseded by §29.7 entry 56)

> **Superseded:** docs are written in English, and the ones ported in Portuguese are being translated ([#26](https://github.com/benalexb/zappaz-go/issues/26)). The table below still says what the Go rewrite had to change in each file.

Port the TS `docs/*.md` and `docs/chat/**` into zappaz-go `docs/` and update every statement that the Go rewrite makes false. At minimum:

| File | What changes |
|---|---|
| `README.md` (root) | Stack (Go + whatsmeow + PostgreSQL + React), commands (`make …` instead of `bun run …`), Docker usage, "Zappaz Lite" → "Zappaz". |
| `docs/architecture.md` | The Mermaid diagram (Go server, whatsmeow, native WebSocket at `/api/ws`, PostgreSQL with `whatsmeow_*` tables), module list, data flow. |
| `docs/backend.md` | Rewrite for the Go packages (§4), jobs (§22), configuration loading (§6), migrations (goose, §7.5). |
| `docs/environment.md` | `NODE_ENV` → `APP_ENV`; remove `MASTERPASS`, Prisma and Better Auth wording (`CLIENT_SECRET` signs session cookies and cursors); keep every other variable and its description. |
| `docs/realtime.md` | Socket.IO → the §11.1 protocol; keep the event names and payloads; document close codes. |
| `docs/frontend.md` | `web/` location, the realtime and auth clients (§24.3, §24.4). |
| `docs/deployment.md` | The Go Dockerfile and compose files (§25.3, §25.4), healthcheck command, `ffmpeg` in the image. |
| `docs/mcp.md`, `docs/api.md`, `docs/sdk.md`, `docs/webhook-payloads.md` | Server name `zappaz`, GET 405 note, the §17.6 event table, "Zappaz Lite" → "Zappaz". |
| `web/src/**/AGENTS.md` | "Socket.IO" → "WebSocket (`@/lib/realtime-socket`)"; "Better Auth" client wording → "our own authentication client (`@/lib/auth-client`)". |

~~Keep the Portuguese tone and formatting of the originals. Do not translate them to English.~~ Superseded by §29.7 entry 56.

### 24.8 Frontend tests

TS kept frontend and backend tests together under `test/`. Move a test file to `web/test/<same area>/` when **neither it nor any file it imports or spawns** (fixtures included) imports `server/`, `@server`, `@lib/`, `@db/`, `@services/`, `@modules`, `baileys`, `better-auth/crypto` or Prisma. Use this check from the zappaz-lite root to list candidates, then confirm by reading each fixture:

```bash
for f in $(find test -name '*.test.ts' -o -name '*.test.tsx' | sort); do
  dir=$(dirname "$f")
  fixtures=$(grep -oE "[A-Za-z0-9_-]+-fixture\.tsx?" "$f" | sort -u | sed "s|^|$dir/|")
  if ! cat "$f" $fixtures 2>/dev/null | grep -qE "server/|@server|@lib/|@db/|@services/|@modules|'baileys'|better-auth|prisma|@socket\.io/bun-engine|from 'socket\.io'"; then echo "$f"; fi
done
```

At the pinned commit this selects 86 files: 64 in `test/chat/`, 7 in `test/realtime/` (the client side), 5 in `test/account/`, 4 in `test/frontend/` (not `routes.test.ts`), 3 in `test/webhooks/`, and one each in `test/hooks/`, `test/layout/` and `test/sessions/`. The `*-browser.test.ts` files among them skip when Chrome is missing (`CHROME_PATH`, `google-chrome` or the macOS app), except under `CI=true`, where they fail. Fix their relative imports (`../../src/…` keeps working because the folder depth is the same inside `web/`). Update the `socket.io-client` mocks as §24.3 says. One of the 86, `test/chat/schema.test.ts`, tests the Prisma schema directly, so it is backend behaviour too: `TestChatConstraints` in `internal/db` replaces it.

Everything else in TS `test/` is **backend behaviour**: port its cases to Go tests in the owning package (each plan section names the TS tests to port), then leave the TS files behind. `test/frontend/routes.test.ts` becomes the Go SPA handler test (§8.10).

`bun test ./test` in `web/` must pass, and `bunx tsc -b` must type-check. Both run in CI (§25.5).

---

## 25. Build, tooling, Docker and CI

### 25.1 The binary

`cmd/zappaz/main.go` is a thin dispatcher (no CLI library):

| Command | Behaviour |
|---|---|
| `zappaz` or `zappaz serve` | Load config (§6), set up logging (§23), open the pool, run migrations (§7.5), bootstrap the admin (§9.7), start jobs, engine and HTTP server (§22.3), wait for a signal (§8.12). |
| `zappaz migrate` | Config, pool, migrations, exit 0. Errors → exit 1 with one log line. |
| `zappaz create-admin` | §9.7. |
| `zappaz healthcheck` | `GET http://127.0.0.1:$PORT/health` (PORT default `3001`, read directly from the environment: this command must not require the full configuration) with a 3 s timeout; exit 0 on 200, else 1. Used by Docker (§25.3), so the runtime image needs no `curl`. |
| `zappaz version` | Print `zappaz <Version> (<Commit>)` and exit. |
| anything else | Print a short usage text to stderr, exit 2. |

`internal/buildinfo` holds `var Version = "dev"` and `var Commit = ""`, set at build time with `-ldflags "-X github.com/benalexb/zappaz-go/internal/buildinfo.Version=… -X …Commit=…"`. Users: the MCP server implementation version (§20.1), the Nominatim `User-Agent` (§15.9) and `zappaz version`.

Build with `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X …" -o bin/zappaz ./cmd/zappaz`. Every dependency in §5 is pure Go, so the binary is static.

### 25.2 Makefile

Targets (each a few lines; `.PHONY` all of them):

| Target | Does |
|---|---|
| `dev-db` / `dev-db-down` | `docker compose -f docker/docker-compose.dev.yml up -d --wait` / `down` |
| `dev` | Run the Go server (`go run ./cmd/zappaz serve`) and `cd web && bun run dev` together; stop both on Ctrl-C (`trap 'kill 0' INT TERM` in a subshell). |
| `generate` | `sqlc generate` (§7.6). |
| `web-build` | `cd web && bun install --frozen-lockfile && bun run build`, then `go run ./internal/web/precompress internal/web/dist` (§8.10), then `touch internal/web/dist/.gitkeep` |
| `build` | `web-build`, then the `go build` line above with `VERSION ?= $(shell git describe --tags --always --dirty)` and `COMMIT ?= $(shell git rev-parse --short HEAD)`. |
| `size` | `build`, then fail when `bin/zappaz` is 40,000,000 bytes or more (§1.3). CI checks the binary in the Docker image against the same limit. |
| `test` | `go test -race -count=1 ./...` (needs `ZAPPAZ_TEST_DATABASE_URL` or the dev database, §26.2). |
| `test-web` | `cd web && bun test ./test` |
| `lint` | `golangci-lint run` and `cd web && bunx biome ci src shared vite.config.ts` |
| `vuln` | `govulncheck ./...` |
| `check` | `generate`, then `git diff --exit-code` on generated files, then `lint`, `test`, `test-web`. The one command to run before every commit. |
| `docker` | `docker build -f docker/Dockerfile --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) -t zappaz:$(VERSION) .` |
| `golden-ts` | §26.5 |
| `clean` | remove `bin/` and `internal/web/dist/*` except `.gitkeep` |

**Tools** (pinned; document the install commands in `README.md`):

- `sqlc` v1.31.1: `go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1` (needs a C compiler for its PostgreSQL parser) or the `sqlc/sqlc:1.31.1` Docker image. Do **not** add sqlc to `go.mod` as a tool dependency: it would pull its whole dependency tree into the module graph.
- `golangci-lint` v2.15.0 (the official install script or `go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0`).
- `govulncheck` from `golang.org/x/vuln` v1.10.0 (`go install golang.org/x/vuln/cmd/govulncheck@v1.10.0`).
- Bun 1.5.x for the frontend (the lockfile was written by 1.4.3; 1.5.0 is current).

### 25.3 Docker image (`docker/Dockerfile`)

Three stages. Pin every base image by tag (add digests when you first build it):

```dockerfile
# syntax=docker/dockerfile:1.7
FROM oven/bun:1.5.0-alpine AS web
WORKDIR /src/web
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY web/ ./
RUN mkdir -p ../internal/web/dist && bun run build

FROM golang:1.27.5-alpine3.24 AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=web /src/internal/web/dist/ ./internal/web/dist/
ARG VERSION=dev
ARG COMMIT=
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -ldflags "-s -w -X github.com/benalexb/zappaz-go/internal/buildinfo.Version=${VERSION} -X github.com/benalexb/zappaz-go/internal/buildinfo.Commit=${COMMIT}" \
    -o /out/zappaz ./cmd/zappaz

FROM alpine:3.25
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
```

- Alpine's `ffmpeg` package ships both `ffmpeg` and `ffprobe` (§16.6). Check with `docker run --rm --entrypoint sh zappaz:dev -c 'ffmpeg -version && ffprobe -version'`.
- Migrations run inside `serve` (§7.5); there is no separate migrate step like TS's `db:migrate:deploy && start`.
- `.dockerignore`: `.git`, `**/node_modules`, `bin`, `internal/web/dist/*` (except `.gitkeep`), `storage`, `.env*`, `**/*.test`, `coverage*`, `docs/reference` (not needed in the image).
- Size budget: < 160 MB compressed (§1.3). If ffmpeg pushes it over, record the measured size in `docs/DECISIONS.md` rather than dropping features.

### 25.4 Compose files

- `docker/docker-compose.dev.yml`: only `postgres:17-alpine` (TS used 14; the plan targets ≥ 16, §7.1) with the same healthcheck, volume and `127.0.0.1:5432:5432` port as TS. Drop the `drizzle-gateway` service and `MASTERPASS`.
- `docker/docker-compose.prod.yml`: port the TS file service by service. Changes: `NODE_ENV` → `APP_ENV: production`; the app healthcheck becomes `test: ["CMD", "zappaz", "healthcheck"]` with `start_period: 30s` (TS needed 120 s for Bun and Prisma); everything else (networks `backend` internal plus external `dokploy-network`, volumes, logging limits, `init: true`, `postgres:17-alpine`, every environment variable and its default) stays.
- `docker/.env.compose.example` and `docker/.env.dockerfile.example`: port with the same comments (§6.4).

### 25.5 Continuous integration (`.github/workflows/ci.yml`)

Trigger on `push` to `main` and on `pull_request`. Use the current major versions of the official actions (`actions/checkout`, `actions/setup-go`, `oven-sh/setup-bun`, `golangci/golangci-lint-action`); pin them by major tag and let Dependabot bump them (`.github/dependabot.yml` for `gomod`, `npm` in `/web`, `github-actions` and `docker`, weekly).

| Job | Steps |
|---|---|
| `go` | Service container `postgres:17-alpine` (`POSTGRES_PASSWORD=postgres`, health-checked). `setup-go` with `go-version: 1.27.5`. `sudo apt-get install -y ffmpeg poppler-utils poppler-data`. `go mod verify`. `sqlc diff` (via the `sqlc/sqlc:1.31.1` image) must be clean. `golangci-lint` v2.15.0. `go test -race -count=1 ./...` with `ZAPPAZ_TEST_DATABASE_URL=postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable` and `CI=true` (database tests must fail instead of skip, §26.2). `govulncheck ./...`. |
| `web` | `setup-bun` with `bun-version-file: web/package.json` (the `packageManager` field, 1.5.0). `browser-actions/setup-chrome` pinned to Chrome for Testing 158.0.8127.88, its path passed as `CHROME_PATH`. In `web/`: `bun install --frozen-lockfile`, `bunx biome ci src shared vite.config.ts`, `bunx tsc -b`. Then `make test-web` from the root, the same command developers run (`bun test --max-concurrency 1 ./test`; includes the contract tests against the committed `testdata/contracts`, §26.4). With `CI=true`, browser tests fail instead of skipping when Chrome is missing. Then `bun run build` in `web/`. |
| `docker` | Needs `go` and `web`. `docker build -f docker/Dockerfile -t zappaz:ci .`, then `docker run --rm zappaz:ci version`, then the voice and media tests of `internal/media` and `internal/wa` inside the image, because its `ffmpeg` is not the one of the `go` job, then a smoke test with compose: start `postgres:17-alpine`, wait until it accepts TCP connections (`pg_isready -h 127.0.0.1`, max 60 s), start the image with a test `CLIENT_SECRET` and `APP_URL=https://zappaz.test`, wait until `zappaz healthcheck` passes (max 60 s); print the app logs if the job fails, `curl -fsS localhost:3001/health`. Print the compressed image size (`docker save zappaz:ci | gzip | wc -c`) in the job summary. |

The `go` job must not depend on the frontend build: `internal/web/dist/.gitkeep` keeps the embed valid, and the SPA handler test (§8.10) builds its own fake `dist` in a temp dir.

### 25.6 Lint configuration (`.golangci.yml`, golangci-lint v2 format)

```yaml
version: "2"
run:
  timeout: 5m
linters:
  default: standard            # errcheck, govet, ineffassign, staticcheck, unused
  enable: [bodyclose, errorlint, forbidigo, gosec, misspell, nilerr, noctx, rowserrcheck, sqlclosecheck, unconvert, usestdlibvars]
  settings:
    forbidigo:
      analyze-types: true
      forbid:
        - pattern: ^time\.Now$
          msg: "use clock.Now() (UTC, millisecond precision, fakeable; §7.1)"
        - pattern: ^http\.(Get|Head|Post|PostForm)$
          msg: "outbound HTTP goes through internal/outbound (§18)"
        - pattern: ^http\.(DefaultClient|DefaultTransport)$
          msg: "outbound HTTP goes through internal/outbound (§18)"
        - pattern: ^os\.(Getenv|LookupEnv|Environ)$
          msg: "only internal/config reads the environment (§6.1)"
        - pattern: ^fmt\.Print(f|ln)?$
          msg: "log with slog (§23)"
  exclusions:
    rules:
      - path: _test\.go
        linters: [forbidigo, gosec, noctx]
      - path: ^internal/clock/
        linters: [forbidigo]
      - path: ^internal/outbound/
        text: "http\\."
        linters: [forbidigo]
      - path: ^internal/config/
        text: "os\\."
        linters: [forbidigo]
      - path: ^cmd/zappaz/
        linters: [forbidigo]
```

`forbidigo` cannot see composite literals, so add an **architecture test**, `internal/archtest/archtest_test.go`, that parses every non-test `.go` file under `internal/` and `cmd/` with `go/parser` and fails on:

- a composite literal of type `http.Client` or `http.Transport` outside `internal/outbound/` and `cmd/zappaz/` (the healthcheck client, loopback only);
- an import of `os/exec` outside `internal/media/` (ffmpeg and the PDF tools, §16.6), or of the client package `go.mau.fi/whatsmeow` itself outside `internal/wa/…` and `internal/app/` (only the engine talks to WhatsApp; the `proto/…`, `types` and `util/log` subpackages may be imported where the plan uses them);
- an import of `internal/httpapi` from any package except `internal/app` (§4).

Keep the allow-lists in one table at the top of the test, each entry with the section that justifies it.

---

## 26. Testing strategy

### 26.1 Principles

- Port **test cases**, not test code. Every plan section ends with its test list; the TS tests under `test/` (named in each section) are the source of the cases and their expected values. Keep a checklist in each PR of the TS test files whose cases were ported.
- Standard library only: `testing`, `httptest`, `go-cmp` for diffs. Table-driven tests with `t.Run`. `t.Parallel()` wherever the test does not touch process-global state.
- Process-global state is limited to `clock` and `slog.Default()`. Tests that swap them use `clock.Set(t, fn)` / `logging.Capture(t)` (both restore on `t.Cleanup`) and do **not** call `t.Parallel()`.
- No sleeps to wait for asynchronous work. Use channels, `testutil.Eventually(t, cond, 2*time.Second)` (polls every 10 ms) only where the code under test is truly asynchronous (webhook workers, realtime fan-out), and fake clocks for timers.
- Every bug fix starts with a failing test.
- `go test -race ./...` is always green. Do not mark a milestone done with a skipped database test (§26.2).

### 26.2 Database tests

`internal/testutil/testdb`:

```go
// New returns a pool connected to a fresh, fully migrated database that is dropped when the test ends.
func New(t testing.TB) *pgxpool.Pool
```

- Connection: `ZAPPAZ_TEST_DATABASE_URL`, default `postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable` (the dev compose database). Unreachable → `t.Skip("PostgreSQL not available")` locally, but `t.Fatal` when `CI=true`.
- **Template database.** The first call in a test binary takes `pg_advisory_lock(<fixed key>)` on the admin connection (packages run as parallel processes), creates `zappaz_test_tpl_<hash of the migration files>` if it does not exist, runs goose `Up` and the whatsmeow `Upgrade` in it, closes every connection to it, and releases the lock. Each `New(t)` then runs `CREATE DATABASE zappaz_test_<random> TEMPLATE zappaz_test_tpl_<hash>` (milliseconds) and registers `DROP DATABASE … WITH (FORCE)` on cleanup. Changing a migration changes the hash, so a stale template is never reused.
- Fixture builders in `internal/testutil/fixtures` (`fixtures.User(t, pool, opts)`, `fixtures.Session(...)`, `fixtures.Conversation(...)`, `fixtures.Message(...)`, `fixtures.APIKey(...)` returning the plaintext key). Builders insert through the real queries, never raw SQL that could drift from the schema.

### 26.3 Fakes and seams

| Seam | Fake | Used by |
|---|---|---|
| WhatsApp engine, as seen by handlers | small interfaces declared by each consumer (§12.2), with fakes in the consumer's `_test.go` | `sessions`, `waapi`, `chat`, `mcpserver`, `realtime` |
| whatsmeow client, as seen by the runtime | an unexported `waClient` interface in `internal/wa` listing exactly the `*whatsmeow.Client` methods the runtime calls (signatures in Appendix C); production passes the real client | `wa` lifecycle, send and action tests |
| `MessageSink`, `SessionStore`, `Forwarder` (§12.2) | in-memory recorders | `wa` |
| Outbound HTTP | `httptest.Server` plus the test-only `AllowPrivate` option of §18.6 | `outbound`, `webhooks`, `media`, link previews |
| Storage | the fs driver in `t.TempDir()`; an S3 fake built on `httptest` that implements PutObject, GetObject (with Range), HeadObject, ListObjectsV2 and DeleteObjects (about 200 lines) | `media` |
| ffmpeg, poppler-utils | the real binaries when present, else `t.Skip`; CI installs it, so these tests always run there | `media`, `waapi` voice |
| Time | `clock.Set` and injectable timers | jobs, budgets, rate limiters, cursors, retention |

### 26.4 Contract tests

The frontend and API consumers depend on exact JSON. Three layers protect it:

1. **Golden DTOs (Go → frontend).** Go tests in `chat`, `realtime`, `webhooks` and `sessions` build representative DTOs and events from fixtures and compare them with `testdata/contracts/<name>.json` (`go test ./... -update` rewrites the files; review the diff). Cover at least: every message type in `MessageDTO` (text, each media kind with and without thumbnail, location, live location, contacts, reaction list, poll with votes, reply, deleted), `ConversationDTO` with and without contact and last message, `ContactDTO`, `MediaDTO` page, library page, message page with cursors and boundaries, every §11.7 server event (`chat.session.state` with and without `syncProgress`, `chat.contact.upserted`, `chat.message.upserted`, `chat.media.updated`, `chat.conversation.upserted`, `chat.conversation.deleted`, `chat.typing`, `chat.session.revoked`), `app.invalidate` for each resource, `app.resync`, `logs.entry`, `logs.revoked`, the subscribe acks (success and each error), and `WebhookLog`.
2. **Frontend validation.** `web/test/contracts/contracts.test.ts` maps each golden file to the zod schema that parses it in the app (`messageSchema`, `conversationSchema`, `messagePageSchema`, `mediaPageSchema`, `libraryPageSchema`, `chatEventSchema(...)`, `subscribeAckSchema`, `historySyncProgressSchema`, `webhookLogSchema`, `logEventSchema`, `logSubscriptionAckSchema`, and the invalidation schema in `realtime-app.ts`, exported for the test) and asserts `safeParse(...).success`, printing the issues on failure. A golden file without a mapping fails the test, so new contracts cannot be forgotten.
3. **Captured responses (TS → Go).** For endpoints the frontend types only with TypeScript interfaces (sessions, webhooks, users, API keys, auth), compare Go responses with the TS responses in `docs/reference/http-captures.md` and the OpenAPI schemas (§21.5): same key set, same JSON types, same nullability. Values such as ids and timestamps are masked before comparing.

### 26.5 Golden fixtures generated from TS

Used by the normalizer (§13.13) and the send-response JSON (§15.10, whose reference test parses `WAProto.proto`):

- `tools/ts-golden/normalize.ts` reads `internal/wa/normalize/testdata/*.input.json`, decodes each envelope with Baileys' `proto.WebMessageInfo.fromObject`, runs zappaz-lite's `normalizeWhatsappMessage` (and `webhookMessage` where the case covers it) and writes `*.ts.json` next to the input.
- Run it from the zappaz-lite checkout so Bun resolves zappaz-lite's dependencies and path aliases, and with a throwaway environment so its config loads without touching a database:

  ```bash
  cd ../zappaz-lite && bun install --frozen-lockfile
  CLIENT_SECRET=golden DATABASE_URL=postgres://golden@127.0.0.1:1/golden NODE_ENV=test \
    bun --no-env-file --tsconfig-override ./server/tsconfig.json ../zappaz-go/tools/ts-golden/normalize.ts ../zappaz-go/internal/wa/normalize/testdata
  ```

  The script imports zappaz-lite modules by path (`../zappaz-lite/server/src/lib/whatsapp-event-normalizer.ts`) and Baileys through `../zappaz-lite/node_modules/baileys`. `make golden-ts` wraps this command.
- The generated `*.ts.json` files are committed. The Go test normalizes the same input and compares with `cmp.Diff` after decoding both to `any`. A deliberate difference (§29) is expressed as a small, commented patch applied to the TS output inside the test, never by editing the committed file.
- `tools/` is excluded from the Docker build context and from `go build`: the only Go file, `tools/bench/replay/main.go`, needs the build tag `load`.

### 26.6 Manual end-to-end (before calling M12 done)

With a real phone and a test WhatsApp account (never a personal one), on a fresh database:

1. Log in as the bootstrap admin; create a user, a session-scoped and a global API key.
2. Create a session, scan the QR, see `open`, the profile picture and contact names appear; restart the server and see it reconnect without a QR.
3. Exchange text, image, voice note, video, document, sticker, location, contact, reaction, edit, delete-for-everyone and a poll in a DM and in a group; check the chat UI, the API message queries, media download (including Range requests in the browser's video player) and the webhooks (use a local receiver such as `python3 -m http.server` behind a tiny handler, or a `webhook.site`-style service you control).
4. Send through the API with each media source (URL and base64), `delay`, `quoted` and the signature; send a voice recording from the chat UI.
5. Group actions: create, rename, add/remove/promote/demote, invite link, picture; privacy settings; block and unblock.
6. MCP: connect Claude Code (or another MCP client) with the `session` preset and call `send_text_message` and `get_webhook_logs`.
7. Log out from the phone and from the app; delete the session; confirm the `whatsmeow_*` device row and the media files are gone.
8. Run the `//go:build whatsapp` integration test (§12.17).

Record the date, the phone's WhatsApp version and any issue in `docs/DECISIONS.md`.

---

## 27. Milestones and acceptance criteria

Work through the milestones **in order**. Each one ends in a working, tested state, so the project can pause after any of them. A milestone is done only when every acceptance item is true and was **checked by running it**, not by reading code.

**Every milestone** also requires, in addition to its own list:

- `make check` passes (generated code clean, lint, `go test -race ./...` with a real database, and, from M3 on, the frontend tests);
- new behaviour has the tests listed in its plan section, and the TS test files whose cases were ported are listed in the milestone's commit message or `docs/PROGRESS.md`;
- every deliberate difference from TS found while implementing is in §29 (or `docs/DECISIONS.md` if the plan did not foresee it);
- `docs/PROGRESS.md` is updated: milestone, date, what was done, what was deferred and why.

Commit at the end of each milestone (and at smaller checkpoints) with a message starting `M<n>:`. Do not push, rewrite published history or open pull requests unless your human asks you to.

### M0: Bootstrap

Scope: §2.3, §4, §5, §6, §23, §25.1, §25.2, §25.6; packages `buildinfo`, `clock`, `jsutil`, `apperr`, `validate`, `logging`, `config`, `archtest`.

- [x] `go.mod` has the module path, `go 1.26.0`, `toolchain go1.27.4`, and exactly the §5 dependencies at the pinned versions (`go list -m all | grep -E 'whatsmeow|pgx|chi|coder/websocket|go-sdk|minio|goose|mimetype|go-qrcode|x/image|x/sync|go-cmp'`). `go list -m all` shows each §5 module at its pin, and `go.mod` has `go 1.26.0` and `toolchain go1.27.4`.
- [x] The directory layout of §4 exists (empty packages may hold a `doc.go`), plus `AGENTS.md`, `LICENSE` (MIT, copyright line kept), `README.md` (skeleton), `docs/DECISIONS.md`, `docs/PROGRESS.md`, `.env.example`, `.gitignore`, `.dockerignore`, `docker/docker-compose.dev.yml`. Every §4 package is under `internal/`, and the listed root files and `docker/docker-compose.dev.yml` are in the tree. `TestArchitecture` checks the import rules.
- [x] `config.Load` implements every variable and rule of §6 with table tests (each error message, the never-print-values rule, `.env` loading only in development). `TestErrorMessages`, `TestSecretsStayOutOfTheError`, `TestDefaultsAndOrigins` and `TestDotEnv` in `internal/config`.
- [x] `jsutil` passes `testdata/jsutil.json` (§13.1); `logging` passes §23.5; `clock` and `apperr` have tests. `jsutil.TestFixtures`, `TestSanitizeText` and `TestRedactsKeysPayloadsAndURLs` in `logging`, `TestNowIsUTCMilliseconds`, and `TestConstructorsUseTypeScriptDefaults` in `apperr`.
- [x] `zappaz version` prints the injected version; unknown commands exit 2. `TestVersionUsageAndHealthcheck` in `cmd/zappaz` checks the version output and exit code 2.
- [x] `.golangci.yml` and the architecture test are in place and pass. `make check`: golangci-lint 0 issues and `TestArchitecture` passes.
- [x] `.github/workflows/ci.yml` exists with the three jobs of §25.5 (the `web` and `docker` jobs may be marked `if: false` until M3 and M11, with a comment). `ci.yml` has the `go`, `web` and `docker` jobs, and all three passed on PR #10.

### M1: Database

Scope: §7 (schema, pool, transactions, advisory locks, migrations, sqlc), §26.2, `zappaz migrate`.

- [x] `00001_init.sql` creates every table, index, constraint and the last-admin trigger of §7.2 and §7.4; `goose down` then `up` round-trips on a test database. `TestGooseDownThenUp` and `TestLastAdminTrigger` in `internal/db`.
- [x] `zappaz migrate` on an empty database creates the app tables **and** the `whatsmeow_*` tables; running it twice is a no-op. `TestMigrateCommand` and `TestMigrateTwiceOnEmptyDatabase` check the app and `whatsmeow_*` tables and the second no-op run.
- [x] `testdb.New` works with the template database; ten parallel tests each get an isolated database. `TestParallelDatabases` in `testdb`.
- [x] Tests for: the last-admin trigger (demote, ban and delete of the last non-banned admin fail; other admins can be changed), every advisory-lock key function (§7.4, exact `int64` values), `db.InTx` commit, rollback and panic paths, pg error mapping (unique → 409 path). `TestLastAdminTrigger`, `TestAdvisoryLockKeys`, `TestInTxCommitRollbackAndPanic` and `TestMapError` in `internal/db`.
- [x] `sqlc generate` is clean and the generated code is committed. `make check` runs `sqlc generate` and fails on a diff in `internal/db/dbq`.

### M2: HTTP platform and authentication

Scope: §8 (all), §9 (all), the `/api/auth/*` and admin-user parts of §19.1, `zappaz serve` (without engine), `zappaz create-admin`, `zappaz healthcheck`.

- [x] Every response in §9.4, including error bodies and `Set-Cookie` attributes, is reproduced by a handler test (compare with the captures in `docs/reference/http-captures.md`). `TestAuthHTTP` and `TestSessionCookieProductionAndPassword` in `internal/auth`. `TestOpenAPIResponseSchema` checks the bodies against the document.
- [x] Security headers, CORS headers (with and without `Origin`, preflight), `privateResponse`, body limits (`413` shape), the rate limiter headers and message, client IP with and without `TRUST_PROXY`: one test each, values from §8. `TestPlatformHeadersAndRoutes`, `TestRecoverAndBodyCapacity`, `TestRateLimiter` and `TestClientIP` in `internal/httpapi`.
- [x] API key verification order and its rate limit (one atomic SQL statement) under concurrency: 200 parallel requests on a key with `rateLimitMax=120` give exactly 120 successes. `TestAPIKeyRateLimit` sends 200 parallel requests and gets exactly 120 successes and 80 rate-limited.
- [x] Guard order tests for every guard stack of §9.6 with cookie, global key, session key, foreign session, unknown session, banned user, admin. `TestGuards` in `internal/auth`.
- [x] First start on an empty database creates the admin from `ADMIN_EMAIL`/`ADMIN_PASSWORD`; `ADMIN_RESET_PASSWORD=true` resets it; the warning text matches TS. `TestBootstrap` in `internal/auth`.
- [x] Manual: `curl` sign-in returns the cookie; `/api/auth/get-session` with it returns the user; `/health` returns `{"ok":true}`; `zappaz healthcheck` exits 0; `SIGTERM` shuts down within the deadline. The §26.6 run signed in with the cookie and the UI loaded the session. The compose smoke test and the CI `docker` job got `{"ok":true}` from `/health`. `TestVersionUsageAndHealthcheck` runs `zappaz healthcheck`. The M2 record has `serve` stopping on SIGTERM.

### M3: Events, realtime and the frontend swap

Scope: §10, §11, §24 (all), the app-invalidation publishers for users and API keys.

- [x] `web/` builds (`make web-build`), `bun test ./test` in `web/` passes with the 85 moved tests (§24.8), and `bunx tsc -b` is clean. `make check` builds the frontend (`tsc -b && vite build`) and runs every file under `web/test` (382 pass, 8 skip, 0 fail on M11).
- [x] `realtime-socket.ts` and `auth-client.ts` tests (§24.3, §24.4) pass. `web/test/realtime/realtime-socket.test.ts` and `web/test/account/auth-client.test.ts` run in `make test-web`.
- [x] The Go realtime server passes §11.9: handshake rejections reach the client as `connect_error` frames, budgets, heartbeat timeout (`4408`), periodic re-authentication (`4000` after revoking the cookie), saturation resync, subscription limits and acks. `TestRealtimeRejections`, `TestBudgetLimits`, `TestRealtimePingTimeout`, `TestRealtimeRevokedCredentials`, `TestRealtimeResync` and `TestRealtimeSubscriptionLimit` in `internal/realtime`.
- [ ] Manual, in a browser against `make dev`: log in, the WebSocket opens (one connection per tab), edit the profile, change the password (other tabs get logged out), create/list/revoke API keys, manage users as admin, and see another tab update through `app.invalidate` without a reload. The browser console has no CSP violations. Partial: sign-in, the WebSocket and live chat updates were used throughout the §26.6 run, and an API key was created and deleted for the `/docs` pass. Profile edit, a password change logging other tabs out, user management and a CSP console check are not recorded.

### M4: WhatsApp engine core and sessions

Scope: §12.1–§12.7, §12.11, §12.14, §12.16, §14.10, §19.2, the session parts of §11 (`chat.session.state`) and §17's `connection.update` forwarding (log-only until M9).

- [x] Engine unit tests of §12.17 for lifecycle, QR and stale generations pass with the fake client. `TestLifecycle`, `TestOpenRowWithoutClientConnects`, `TestConnectAfterTerminalClose` and the logout-during-dial tests in `internal/wa`.
- [x] Session REST routes of §19.2 match the OpenAPI document and the TS response bodies (create quota per user under concurrency, `waitUntil` ceiling, archive/un-archive, remove). `TestSessionRoutes`, `TestCreateQuotaUnderConcurrency` and `TestOpenAPIResponseSchema`.
- [ ] Manual with a test phone: create a session in the UI, the QR appears, scan it, the status becomes `open` and the profile picture shows; restart the server and the session reconnects **without** a QR; disable and enable; log out from the app (device row deleted); log out from the phone (status `close`, `reason` logged out); let a QR expire (closed, QR cleared); delete the session (device and data gone). Partial: create, QR, scan, `open`, the profile picture, and reconnect after restart without a QR are recorded (`595d780`). Disable and enable, logout from each side, QR expiry and delete are still open: run them on a throwaway session (`docs/DECISIONS.md`, "manual run of §26.6").

### M5: Normalization and ingestion

Scope: §12.8–§12.10, §12.12, §13 (all), §14.1–§14.4, §26.5.

- [x] `tools/ts-golden` produces the TS outputs and every golden case of §13.13 passes against them (differences only through commented §29 patches). `make golden-ts` writes the fixtures and `TestGoldenFixtures` in `internal/wa/normalize` matches them.
- [x] Chat-store integration tests of §14.11 for identity, inserts, edits, revokes, reactions, polls, receipts, unread counts and history resurrection pass. `TestStoreMessageMergesPhoneAndLID`, `TestStoreMessageDuplicateClientRequestAndUnread`, `TestUpdateEditRevokeReceiptPollAndLiveLocation`, `TestReactionsReplaceOnlyNewer` and `TestHistoryDoesNotMarkUnreadAndRespectsDeletion` in `internal/chat`.
- [x] History sync (with `syncFullHistory` on a test account) imports conversations and messages without marking them unread, reports progress, and completes once. A test account with `sync_full_history` set before pairing imported 112,690 messages in 703 conversations on 2026-12-04. `TestIngest` covers progress and completion, and `TestHistoryDoesNotMarkUnreadAndRespectsDeletion` covers unread.
- [ ] Manual: messages, edits, deletes, reactions and receipts from the phone appear in the database within a second; nothing is persisted for newsletters, peer messages or ignored groups. Partial: live messages, deletes and reactions were stored during the §26.6 run, and `TestStoreMessageSkipsIgnoredStatusAndGroupUnread` covers what stays out. No row has `edited_at` set, so a live edit from the phone is still open.

### M6: Chat UI backend

Scope: §14.5–§14.9, §19.6, the chat publisher of §11.8, §26.4 layers 1 and 2 for chat DTOs and events.

- [x] Contract goldens for every DTO and chat event exist and validate in `web/test/contracts`. `TestContract` in `internal/chat` and `internal/realtime` writes the goldens, and `web/test/contracts/contracts.test.ts` parses every file.
- [x] Every chat route of §19.6 matches the OpenAPI document; cursor tests (forward, backward, boundaries, tampered, foreign scope) pass. `TestRouteParity`, `TestOpenAPIResponseSchema`, `TestListConversationsRoute`, `TestChatWriteRoutes`, `TestCursorRoundTrip` and `TestCursorRejects`.
- [ ] Manual: the chat UI lists conversations, opens history with infinite scroll, searches, filters unread, marks read, manages labels and quick messages, edits contacts, and shows new messages, typing and deletions live in two tabs. Partial: the chat UI listed and opened conversations from the full import during the §26.6 run. Search, the unread filter, labels, quick messages, contact edits and two live tabs are not recorded.

### M7: Sending

Scope: §15 (all), §18 (all), §16.6 and §16.8 (helpers that sending needs), §19.4 send/edit/delete routes, the chat composer routes.

- [x] SSRF tests of §18.7 pass, including DNS rebinding and redirects; the lint and architecture rules keep every outbound request inside `internal/outbound`. `TestDialerControlRechecksAddress`, `TestDialerUsesResolvedIP`, `TestClientRedirectNotFollowed` and `TestMediaClientRedirectLimit` in `internal/outbound`. The forbidigo rules in `.golangci.yml` keep `http.Get` and the default client out of other packages.
- [x] Send tests of §15.11 pass: response JSON shape (string timestamp, `PENDING`, Baileys key names), signature, mentions, quotes, link previews, delay and typing, edit and delete rules, media from URL and base64 with every size and MIME rule, location (with and without geocoding), contact vCard. `TestSendTextSignsPreviewQuoteDelayMentions`, `TestSendLocationFalsyAndGeocodeError`, `TestSendContactVCard` and `TestEditUnknownKeyAndDeleteNil` in `internal/waapi`, and the `TestSendResponseJSON*` and `TestBuildMedia*` tests in `internal/wa`.
- [x] Manual: send each message type through the API and the chat composer to a test phone (text with link preview, image, video, audio, voice note recorded in the browser, document, location, contact, reply, edit, delete for everyone) and check it on the phone. The owner sent and received each message type in the §26.6 run on 2026-12-04.

### M8: Media

Scope: §16.1–§16.5, §16.7, §16.9, §16.10, §12.13, the media routes of §19.

- [x] Range tests ported from TS pass, plus HEAD, unsafe types as attachments and file-name encoding. `TestServeMedia` in `internal/media` and `TestMediaContent` in `internal/httpapi`.
- [x] Retrieval tests: stored copy, download on demand, concurrent requests share one download, size limit 413, pending → ready/failed persistence, expired media triggers one re-upload request. `TestRetrieveStorageHit`, `TestRetrieveMissingObjectDownloads`, `TestRetrieveConcurrentCallers`, `TestRetrieveStoredTooLarge`, `TestRetrievePersists` and `TestDownloadRetryExpiresAgain`.
- [x] fs and fake-S3 drivers pass the same storage test suite; orphan reconciliation and conversation cleanup tests pass. `TestFSDriver`, `TestS3RoundTrip`, `TestReconcileOrphans` and `TestCleanupConversationRemovesLocalFiles` in `internal/media`.
- [ ] Manual: with persistence off and on (fs), images, videos (seek in the player), voice notes and documents load in the chat UI and through the API; deleting a conversation removes its files. Partial: received media opened in the chat UI during the §26.6 run. Persistence off and on, and a live conversation delete removing its files, are not recorded. `TestDeleteConversationCompletesLocalCleanup` covers the delete.

### M9: Webhooks

Scope: §17 (all), §19.3, the global webhook routes, the log publisher of §11.8.

- [x] Payload goldens for all 23 emitted events (§17.6) exist; the 3 never-emitted events are accepted in configuration. `TestPayloadGoldens` and `TestEventNames` in `internal/webhooks`.
- [x] Dispatcher tests: per-destination order, a slow endpoint does not delay others, overflow drops with a rate-limited warning, snapshot taken at event time, 200-only success, policy refusals write no log row. `TestDispatchOrder`, `TestDispatchSlowDoesNotBlockOther`, `TestDispatchOverflow`, `TestDispatchSnapshot`, `TestGlobalNot200` and `TestDispatchPrivateURL`.
- [x] CRUD quotas (100 per user, 20 per session, 50 global), validation messages, log listing with date rules, synchronous retry. `TestWebhookQuotaSession`, `TestWebhookQuotaUser`, `TestGlobalStoreQuota`, `TestWebhookRoutes`, `TestLogQuery` and `TestRetryParent`.
- [x] Manual: configure a webhook in the UI pointing at a local receiver, see deliveries live in the log drawer, retry one, and check the global webhook receives the same events with its own envelope. A session webhook configured in the UI logged a row per delivery during the §26.6 run, including webhook.site's own 429s (§17.4). The owner considers delivery proven, so the local-receiver re-run was dropped. `TestRetryParent` and `TestGlobalConnectionOpen` cover the retry and the global envelope.

### M10: WhatsApp actions and MCP

Scope: §12.15, §19.5, §20.

- [x] Action handlers return the TS bodies (§12.15) and the documented errors; JID input handling matches `CreateJID` call sites. `TestActionAdapter`, `TestWhatsAppActions`, and the action and group command tests in `internal/wa`.
- [x] MCP tests of §20.4 pass; `tools/list` for both presets equals `docs/reference/mcp-tools-*.json` after date normalization, apart from the English descriptions (§29.7, entry 55). `TestToolsList`, `TestEmbeddedCatalogsMatchReference` and `TestToolCalls` in `internal/mcpserver`.
- [ ] Manual: group create/rename/participants/invite/picture, privacy settings, profile name/status/picture, block/unblock and `is_on_whatsapp` work against a test phone; Claude Code (or another MCP client) connects with each preset and calls a read tool and a send tool. Partial: group actions, privacy settings and MCP with the `session` preset were exercised live in the §26.6 run. Profile name, status and picture, block, is-on-whatsapp and the `user` preset are not recorded live. `TestActionProfileName`, `TestBlockContact`, `TestActionIsOnWhatsApp` and `TestToolsList` cover them with fakes.

### M11: OpenAPI, jobs, Docker and documentation

Scope: §21, §22, §24.7, §25.3–§25.5.

- [ ] `openapi.json` matches the structure of the capture (§21.2); route parity (§21.5) passes; response-schema validation runs in the handler tests of M2–M10.
- [x] `/docs` renders in a browser without console or CSP errors and its "Test request" works with an API key; `/openapi.json` downloads. Signed-in Scalar at `http://localhost:5173/docs` rendered with the nonce set. Test request `GET /api/v1/session` returned 200. The temporary key was deleted.
- [x] Job tests of §22.4 pass; manual: set `MESSAGE_RETENTION_DAYS=1` on a copy of a database with old messages and see the hourly job prune them. `TestJobRemoveMessages` and `TestPruneMessages` cover the job. A clone of the live database had its 2 messages backdated by 3 days. `RemoveMessages` with 1 day and no media store logged `removed 2 messages` and left 0 rows. The live database stayed at 2. The clone was dropped.
- [ ] `make docker` builds; the compose smoke test passes; the image size is recorded.
- [ ] The docs of §24.7 are updated; no doc mentions Prisma, Hono, Baileys, Socket.IO, Better Auth or `NODE_ENV` except in a historical note.

### M12: Parity and hardening

Scope: §26.6, §28, §1.3.

- [x] Every item of §28 is checked, with a note for anything partial. 49 of 49 ([#6](https://github.com/benalexb/zappaz-go/issues/6)). The history-sync toast is partial: the owner accepted it without a look at it.
- [x] The manual end-to-end run of §26.6 is complete and recorded. The owner accepted the run on 2026-12-04 (`docs/DECISIONS.md`, "manual run of §26.6"): Android WhatsApp 2.26.47.82, pairing, reconnect after restart without a QR (`595d780`), a full history import of 112,690 messages in 703 conversations, each message type sent and received, group actions, privacy, MCP, signed-in `/docs`, and the retention clone. Still open: live poll votes through `TestWhatsApp` ([#2](https://github.com/benalexb/zappaz-go/issues/2)), reconnect after a 440 ([#3](https://github.com/benalexb/zappaz-go/issues/3)), logout and delete on a throwaway session (step 7), a live edit setting `edited_at`, and a run of `TestWhatsApp` (step 8). Do not send from the agent.
- [x] The §1.3 targets are measured and recorded in `docs/PROGRESS.md` (idle RSS, cold start, image and binary size). Idle RSS, cold start, image and binary size meet the targets. The stripped binary was 44,597,408 bytes; with the web build embedded gzipped (§8.10) it is 38,424,736 bytes.
- [x] A short load test (a Go program under `internal/testutil/load` behind a build tag, not a new dependency) pushes 1,000 synthetic inbound messages per second through `rt.handle` with a fake client for 60 s: no goroutine or memory growth after it ends, p99 handler time recorded. Ingest is serial per session, so the target is for the process: `TestInboundHandleSessions` drives four sessions on one engine at 262/s each and reached 1,047.99/s, p99 3.62 ms, goroutines 3 to 3, heap flat. `TestInboundHandle` keeps the one-session number as the per-session ceiling (859.37/s on the owner's machine). See `docs/DECISIONS.md`, "load target is per process".
- [x] `govulncheck ./...` is clean or every finding is documented as not reachable.
- [x] `go test -race -count=3 ./...` passes three times in a row (flake check).

---

## 28. Parity checklist

Tick each item when Go matches TS (or the §29 entry). Section numbers say where the behaviour is specified.

**Platform**
- [x] Configuration variables, defaults and validation messages (§6). `TestErrorMessages`, `TestDefaultsAndOrigins`, `TestDotEnv`.
- [x] Startup order, migrations, admin bootstrap, graceful shutdown (§7.5, §9.7, §8.12, §22.3). `TestMigrateCommand`, `TestBootstrap`, `TestServeStartAndShutdownOrder` (runs `serve` in-process, cancels it, and checks HTTP → realtime → jobs → WhatsApp → webhook drain in the logs).
- [x] Health endpoint and Docker healthcheck (§8.11, §25.1). `TestPlatformHeadersAndRoutes`, `TestVersionUsageAndHealthcheck`.
- [x] Security headers, CSP (including `/docs` nonce), CORS, private responses, body limits, rate limiter (§8.5–§8.9). CSP, CORS, the docs nonce and the limiter were already tested. `TestSecurityHeaderSet` checks the full set on a JSON route, the SPA and `/docs`. `TestBodyLimits` checks the JSON cap with a declared and a streamed body (the streamed case was decoded before the fix in `limitedBody`).
- [x] Error envelope, zod-like validation issues, 404/405 JSON (§8.2–§8.4). `TestPlatformHeadersAndRoutes`, `TestValidationOrderHTTP`, `TestMapError`.
- [x] SPA serving and cache headers, PWA files (§8.10, §24.5). `TestServeGzipVariants` (no-cache `/`, `index.html`, `sw.js`, `manifest.webmanifest`; immutable `/assets/*`; both encodings and their ETags), `TestServeSPAFallback`, `TestServeFallsThrough`, `TestServeRange`, `TestServeHead`. The manifest was served as `text/plain`; it is now `application/manifest+json`.
- [x] Log redaction (§23). `TestSanitizeText`, `TestRedactsKeysPayloadsAndURLs`.

**Accounts**
- [x] Sign-in, sign-out, session lookup, cookie attributes and lifetime (§9.2, §9.4). `TestAuthHTTP`, `TestCookieSessionExpiresThroughClock`.
- [x] Profile update, email change (anti-enumeration), password change (revokes sessions and API keys) (§9.4). `TestAuthHTTP`, `TestSessionCookieProductionAndPassword`, `TestProfileUpdateLastNameAndPhone`.
- [x] API keys: create (scopes, expiry), list, delete, verification order, per-key rate limit, `Expirada` display (§9.3). `TestAPIKeyRateLimit`, `TestAPIKeyListDeleteAndExpiry` (list order, own delete, 404 for another user's key, 401 after expiry through `clock`), `web/test/account/api-keys-table.test.ts` (`Expirada` label).
- [x] Admin users: list (role filter, paging), create, update, set role, set password, remove (last-admin and self rules) (§9.4). `TestAdminUsers`, `TestAdminSetRoleAndSetPassword` (set-password revokes that user's sessions and keys).
- [x] Guards for every route (§9.6, §19). `TestGuards`, `TestRouteGuards` (walks the mounted router with `chi.Walk`; every route is in the table and gets the anonymous, role, scoped-key and untrusted-`Origin` checks that apply).

**Sessions and WhatsApp connection**
- [x] Session CRUD, quotas, public DTO, config edits applied live (§14.10, §19.2). `TestSessionRoutes`, `TestUpdateReconfiguresRunningSession`, `TestReconfigureRunningSession`.
- [x] QR pairing, QR timeout, reconnect after restart, logout (both sides), stream replaced, temporary ban (§12.6, §12.7). `TestLifecycle`, `TestOpenRowWithoutClientConnects`, `TestConnectAfterTerminalClose`, `TestConnectKeepsLiveClient`, `TestConnectDuringLogoutWaits`, `TestLogoutDuringDialLogsOutNewClient`, `TestDeleteDuringDialDropsNewClient`, `TestLocalLogout`, `TestRemoteLogoutDoesNotCallLogout`. A live 440 followed by Conectar is still open in [#3](https://github.com/benalexb/zappaz-go/issues/3).
- [x] Profile picture refresh (on connect and hourly) (§12.15, §22). `TestRefreshProfileOnConnect`, `TestProfilePictureJob`.
- [x] Session state and history-sync progress in the UI (§11.7, §12.10). Partial: `TestRealtimeSessionFlow`, history progress and `web/test/chat/status-toasts-browser.test.ts` (the toasts in Chrome with fake state) are tested. A real history sync worked on 2026-12-28, but nobody confirmed that the toasts showed (`docs/DECISIONS.md`, "history-sync toast accepted without a look").

**Chat**
- [x] Ingestion of every message type, edits, revokes, reactions, polls, receipts, live location (§12.9, §13, §14.2). `TestGoldenFixtures`, `TestUpdateEditRevokeReceiptPollAndLiveLocation`, `TestPollVote`, `TestStoreMessageNonImageMedia` (video, document and audio rows). A vote from a live phone is still open in [#2](https://github.com/benalexb/zappaz-go/issues/2) (`TestWhatsApp`).
- [x] Identity merge of phone numbers and LIDs (§14.1). `TestStoreMessageMergesPhoneAndLID`, `TestContactFieldPrecedence`, `TestStoreMessageRefusesTwoConversations`.
- [x] Unread counts and read state; no read receipts sent (§14.3). `TestReadConversationAndReadState`, `TestReadSendsNoReceipt` (the fake client records no call), `TestNoReadReceiptSurface`.
- [x] Conversation list, search, filters, history paging with cursors (§14.6, §14.7). `TestListConversationsPages`, `TestListMessagesPages`, `TestCursorRejects`.
- [x] Stored group messages over REST and MCP, on a disconnected session (§14.7, §20.3). `TestListGroupMessagesPages`, `TestListGroupMessagesNotFound`, `TestListGroupMessagesMediaPath`, `TestGroupMessagesRoute`, `TestMCPGroupMessages`.
- [x] Contacts library, labels, quick messages, media gallery, library (§14.7, §14.8). The earlier save, gallery, library and create tests, plus `TestLabelAndQuickMessageUpdates`.
- [x] Conversation deletion with media cleanup receipts (§14.4, §16.7). `TestDeleteConversationLeavesAReceipt`, `TestCleanupConversationRemovesLocalFiles`, `TestCleanupConversationRemovesS3Objects`. `TestS3IntegrationRoundTrip` (build tag `s3`) also deletes a prefix against a real endpoint when `ZAPPAZ_S3_ENDPOINT` is set.
- [x] Message retention job (§22). `TestPruneMessages`, `TestJobRemoveMessages`. `serve` registers the hourly job. A copy of a database with `MESSAGE_RETENTION_DAYS=1` is still manual.

**Sending**
- [x] API sends: text, image, video, audio, voice note, document, location, contact; `delay`, `quoted`, mentions, signature, link preview (§15). `TestSendTextSignsPreviewQuoteDelayMentions` and the per-kind send tests.
- [x] Chat composer sends, including browser voice recordings (§15.8). `TestSendText`, `TestSendMedia`, `TestSendVoice`, `TestChatSend` (multipart upload route), `TestSendVoiceChromeRecording` (bytes from Chrome 158 `MediaRecorder`, which carry no duration), `web/test/chat/voice-browser.test.ts`.
- [x] Edit and delete for everyone, API and chat (§15.6). `TestEditMessage`, `TestEditMessageMentions`, `TestDeleteMessageForEveryone`, `TestDeleteOutlivesTheRequest`, `TestEditUnknownKeyAndDeleteNil`.
- [x] Send history and usage invalidation (§14.10). `TestSendTextStoresForwardsAndRecordsHistory`, `TestHistoryBucketUsesMondayYear`.
- [x] Response shapes (§15.10). `TestSendResponseJSONText`, `TestChatSend` (chat edit and delete 200 bodies, checked against the OpenAPI schema).

**Media**
- [x] Download on demand, persistence (fs and S3), pending/ready/failed states (§16.5). `TestRetrievePersists`, `TestRetrievePersistenceFailure`, `TestRetrievePendingWhileStoring`, `TestFSDriver`, `TestS3RoundTrip`.
- [x] Range and HEAD requests, safe content types, file names (§16.9). `TestServeMedia`, `TestServeMediaFileNameCut`.
- [x] Thumbnails (stored, sent, link previews) (§16.6). `TestGenerateThumb`, `TestBuildMediaImageThumbnail`, `TestBuildMediaVideoThumbnail`, `TestSendLinkPreview`, `TestStoreLinkPreviewThumbnail`.
- [x] Orphan reconciliation and conversation cleanup worker (§16.7). `TestReconcileOrphans`, `TestCleanupPendingReceipts`, `TestJobConversationMediaCleanup`. `serve` starts the minute job before the engine.
- [x] Media REST routes and base64 endpoint (§19). `TestMediaBytesStored`, `TestWriteBase64`, `TestMediaContent`, `TestMediaLimits`.

**Webhooks**
- [x] Session webhooks CRUD, quotas, secret handling, headers (§17.2, §17.5). `TestStore`, `TestWebhookQuotaSession`, `TestWebhookQuotaUser`, `TestHeadersAndSecret`, `TestWebhookRoutes`.
- [x] All 23 emitted events with the §17.6 payloads; 3 accepted but never emitted. `TestPayloadGoldens`, `TestEventNames`, `TestForwardGoldens` and `TestForwardGoldenSend` (each emitter through its engine handler, name and payload against `internal/wa/testdata/forward`, keys against the §17.6 goldens), `TestForwardGoldensCoverEveryEmittedEvent`. This found the `messages.reaction` sender taken from the target key; it is now the reacting message.
- [x] Delivery, logging of every attempt, retry, log listing and live log drawer (§17.4, §17.5, §11.8). `TestDispatchLogRows`, `TestRetryParent`, `TestLogQuery`, `TestDispatchPublish`, `TestRealtimeServerEvents` (`logs.entry` on the socket), `web/test/webhooks/log-updates-browser.test.ts` (the drawer in Chrome).
- [x] Global webhooks and their envelope (§17.7). `TestGlobalStore`, `TestGlobalNot200`, `TestGlobalConnecting`, `TestGlobalConnectionOpen`.
- [x] Log retention job (§22). `TestWebhookLogCleanup`.

**WhatsApp actions**
- [x] Groups: list, participants, create, update, participants actions, invite link, picture, leave (§12.15). `TestGroupCmdList`, `TestCreateGroup`, `TestUpdateGroup`, `TestParticipant`, `TestInvite`, `TestLeave`, `TestWhatsAppActions`.
- [x] Privacy settings, profile name/status/picture, about, block/unblock, `isOnWhatsApp`, message queries (§12.15, §19.4, §19.5). `TestPrivacySettings`, `TestActionProfileName`, `TestAboutContact`, `TestBlockContact`, `TestActionIsOnWhatsApp`, `TestAPIMessageReads`.

**Realtime**
- [x] Handshake, budgets, heartbeat, re-authentication, close codes (§11.1–§11.6). `TestRealtimeRejections`, `TestBudgetLimits`, `TestRealtimePingTimeout`, `TestRealtimeRevokedCredentials`, `TestRealtimeCloseCodes` (1001 on shutdown, 1003, 1008). Shutdown closed sockets without 1001 before `Hub.Close` was fixed.
- [x] Every server event of §11.7 and every client event of §11.3. `TestRealtimeSessionFlow`, `TestRealtimeChatOrder`, `TestRealtimeServerEvents` (presence, logs, typing and invalidate on the socket).
- [x] Origin suppression of `app.invalidate` for the originating tab (§10, §11.8). `TestBusOrderPanicAndOrigin`, `TestRealtimeOriginSuppression`.

**MCP**
- [x] Access rules, presets, host and origin checks, stateless transport (§20.1, §20.2). `TestRequireMcpAccessRejects`, `TestRequireMcpAccessAllows`, `TestCheckHost`, `TestCheckOrigin`, `TestHandlerMethodNotAllowed`.
- [x] All 42 tools with identical schemas and results (§20.3). `TestToolsList`, `TestMCPWebhooks`, `TestMCPSessions`, `TestToolCalls` (`update_session` and `logout_session` through the tool layer).

**Documentation and tooling**
- [x] `/docs` and `/openapi.json` (§21). `TestOpenAPIAndDocsRoutes` checks auth, JSON, and cache. Signed-in Scalar rendered, the script nonce was set, and Test request `GET /api/v1/session` returned 200. The temporary key was deleted.
- [x] pt-BR documentation updated (§24.7). Product docs describe this stack. Retry no longer claims a `base64Media` rebuild (§29).
- [x] Docker image, compose files, CI (§25). `zappaz:m11` compressed size is 69592625 bytes. The compose smoke returned `{"ok":true}`.

---

## 29. Intentional deviations from zappaz-lite

This is the complete list of behaviour that differs from TS on purpose. Anything not listed here must match TS. If you find another difference you cannot avoid, add it here (or to `docs/DECISIONS.md` with a pointer from here) in the same commit that introduces it.

Kinds: **Platform** (a consequence of the new stack), **Fix** (TS behaviour was a bug), **Hardening** (security), **Perf**, **Product** (a visible change the owner asked for or that the rewrite requires).

### 29.1 Platform and operations

| # | Area | TS | Go | Kind | Section |
|---|---|---|---|---|---|
| 1 | Data | Baileys auth state in `BaileysAuthState`, Prisma schema | whatsmeow `sqlstore` tables and a new app schema. No data migration: start from an empty database and pair every session again. | Platform | §1.2, §7 |
| 2 | Environment | `NODE_ENV` | `APP_ENV` (same values); `MASTERPASS` removed | Platform | §6.2 |
| 3 | Media size limit | `MEDIA_MAX_FILE_SIZE_MB` capped by a Node buffer limit | capped at 1024 | Platform | §6.2 |
| 4 | Passwords | Better Auth scrypt hashes | argon2id (PHC string) | Platform | §9.1 |
| 5 | IDs | random UUID v4 | UUID v7 (time-ordered). Still canonical UUID strings; treat them as opaque | Perf | §7.1 |
| 6 | Sign-in body | Better Auth returned the session `token` in JSON | never returned; the cookie is the only carrier | Hardening | §9.2 |
| 7 | Expired browser sessions | deleted lazily on read | also deleted by an hourly job | Platform | §22.2 |
| 8 | Panics | crashed the request with Hono's default handling | `recoverer` logs and answers the 500 JSON envelope | Platform | §8.2 |
| 9 | Static assets | `/assets/*` served with the default cache policy | `Cache-Control: public, max-age=31536000, immutable` for content-hashed assets | Perf | §8.10 |
| 10 | Logs | pino JSON with nested `extra`; error messages never logged | slog JSON with flat attributes; error messages logged after the same sanitizer; whatsmeow warnings forwarded in development | Platform | §23 |
| 11 | Docker | Bun image; `db:migrate:deploy && start`; healthcheck through `bun -e fetch` | static Go binary on Alpine with ffmpeg; migrations inside `serve`; `zappaz healthcheck`; dev database `postgres:17-alpine` | Platform | §25.3, §25.4 |
| 12 | WhatsApp devices | n/a | orphan whatsmeow devices (no session row) deleted at startup | Platform | §12.4 |

### 29.2 Realtime

| # | TS | Go | Kind | Section |
|---|---|---|---|---|
| 13 | Socket.IO (Engine.IO framing, polling fallback) at `/api/ws` | native WebSocket with the §11.1 JSON protocol at the same path; a small client class keeps the `socket.io-client` API for the frontend | Platform | §11.1, §24.3 |
| 14 | API key accepted in `handshake.auth.apiKey` | only the `X-Api-Key` header (or the cookie) on the upgrade request | Hardening | §11.2 |
| 15 | Authorization re-queried for every event and socket | cached per socket for 5 s (revocation still propagates within 5 s, plus the 15 s sweep) | Perf | §11.4 |

### 29.3 WhatsApp engine

| # | TS (Baileys) | Go (whatsmeow) | Kind | Section |
|---|---|---|---|---|
| 16 | QR timeout left the last QR in the session | QR fields cleared | Fix | §12.6 |
| 17 | `waitUntil` could poll forever in one path | `WaitForQR` always returns within 30 s | Fix | §12.6 |
| 18 | Passkey confirmation not handled (Baileys had none) | treated as a pairing failure with `reason: "passkey_required"` | Platform | §12.6, §30 |
| 19 | Reconnected after `440` (stream replaced) and fought the other client | no reconnect; status `close` | Fix | §12.7 |
| 20 | `connectSession` created a duplicate runtime object | reuses the runtime | Fix | §12.7 |
| 21 | Undecryptable messages stored as placeholder rows | not stored; whatsmeow re-requests them from the phone | Platform | §12.9 |
| 22 | Peer (own-device) protocol messages could reach the pipeline | skipped | Fix | §12.9 |
| 23 | Poll vote envelopes stored as `unknown` rows; live vote decryption disabled | votes decrypted live and applied to the poll; no row for the vote envelope | Fix | §12.9 |
| 24 | `messaging-history.set` forwarded raw arrays | forwards a counts summary `{syncType, progress, chunkOrder, conversations, contacts, messages}` | Perf | §12.10, §17.6 |
| 25 | Call `offline` from the stanza | always `false` (not exposed by whatsmeow) | Platform | §12.12 |
| 26 | Actions on a missing or disconnected runtime answered `200 null` | `409 SESSION_NOT_ENABLED` / `409 SESSION_NOT_CONNECTED` (routes with the connected-session guard still answer its 400 first) | Fix | §12.15 |
| 27 | "get about" returned `setAt` | `setAt: null` (whatsmeow's user info has no timestamp) | Platform | §12.15 |
| 28 | Display picture update errors (other than access denied) were logged and answered success | errors propagate | Fix | §12.15 |
| 29 | Media `directPath` trusted when building download URLs; downloads through the default HTTP stack | `directPath` validated; whatsmeow uses the SSRF-safe media client | Hardening | §12.5, §16.5 |

### 29.4 Sending

| # | TS | Go | Kind | Section |
|---|---|---|---|---|
| 30 | Store failure after a successful send answered 500 (clients retried into duplicates) | logged; the API answers success with the send result | Fix | §15.1 |
| 31 | Presence (typing) errors failed the send | logged at debug; the send continues | Fix | §15.5 |
| 32 | Link previews for sends and edits fetched by Baileys without SSRF checks | fetched by the SSRF-safe client with size limits | Hardening | §15.3, §15.6 |
| 33 | API delete-for-everyone left the row visible in the app's own UI | the stored row becomes a tombstone | Fix | §15.6 |
| 34 | Media MIME = the raw `Content-Type` header only | header parsed (keeping `codecs` for audio), then sniffing, then the file extension; base64 sources are sniffed | Fix | §15.7 |
| 35 | `getFileName` gave `file.jpeg` for `file`; `mime` extensions (`jpeg`, `mpga`) | bug fixed; `mimetype` extensions (`jpg`, `mp3`) | Fix | §15.7 |
| 36 | URL media over the size limit answered a generic 400 | `413 PAYLOAD_TOO_LARGE` "File exceeds N MiB" | Fix | §15.7 |
| 37 | Base64 media with an unknown type | `400` "Could not determine mimetype from the provided source" when sniffing and the file name both fail | Fix | §15.7 |
| 38 | Single contact sent without `displayName` | `ContactMessage.DisplayName` set | Fix | §15.9 |
| 80 | `mentions` of media, contacts and locations checked, then dropped without an error. In text, any JID went out, also `abc` as `@s.whatsapp.net` | sent, as with text; one that is not the JID of a person (phone or LID) or of a bot is a 400 in every kind | Fix | §15.3, §15.7, §15.9 |

### 29.5 Media

| # | TS | Go | Kind | Section |
|---|---|---|---|---|
| 39 | Whole files buffered in memory for downloads, storage reads, base64 and range responses | streamed end to end | Perf | §16 |
| 40 | Media over the size limit on download answered 404 | `413` "Media exceeds N MiB" | Fix | §16.5 |
| 41 | `file-type` MIME names | `mimetype` names (`audio/mpeg`, `audio/wav`); consumers only use prefixes or types both libraries agree on | Platform | §16.3 |

### 29.6 Webhooks

| # | TS | Go | Kind | Section |
|---|---|---|---|---|
| 42 | Every delivery a fire-and-forget task; deliveries could interleave | one ordered queue per destination (1,000 items, overflow dropped with a warning); a slow endpoint only delays itself | Fix | §17.3 |
| 43 | Deliveries shared the non-blocking outbound limiter with link previews (bursts caused 429s) | a separate blocking `WebhookDelivery` semaphore | Fix | §17.3 |
| 44 | Session snapshot (`status`, `jid`) read at send time | taken at event time | Fix | §17.3 |
| 45 | A large response body failed the delivery | at most 64 KiB read; the status is recorded | Fix | §17.4 |
| 46 | Retry rebuilt `base64Media` for legacy logs | legacy branch dropped; logs replay as stored | Platform | §17.5 |
| 47 | Webhook log and send-history date defaults computed once at process start | computed per request | Fix | §14.10, §17.5, §20.3, §21.3 |
| 48 | `chats.upsert`, `chats.phoneNumberShare`, `group.join-request` emitted by Baileys | never emitted (no whatsmeow equivalent); still accepted in configuration | Platform | §17.6 |
| 49 | Webhook payload docs said shapes "vary with WhatsApp and Baileys" | stable documented shapes (§17.6 table in the docs) | Product | §17.6, §21.2 |
| 86 | The details of the click-to-WhatsApp ad that a customer tapped were dropped, so no reader could tell which ad a conversation came from | `ad` on the message in webhooks, stored content and `MessageDTO`, left out without an ad | Product | §13.4, §14.5 |

### 29.7 Product surface

| # | TS | Go | Kind | Section |
|---|---|---|---|---|
| 50 | Product name "Zappaz Lite" in the page title, offline page, PWA manifest and API docs | "Zappaz" | Product | §21.2, §24.5 |
| 51 | MCP server implementation name `zappaz-lite`, version `1.0.0` | `zappaz`, build version | Product | §20.1 |
| 52 | Session cookie `better-auth.session_token` (and `__Secure-` in HTTPS) | `zappaz.session_token` (and `__Secure-zappaz.session_token` in production) | Platform | §9.2, §21.2 |
| 53 | Scalar bundle loaded unpinned from the CDN | pinned version with Subresource Integrity | Hardening | §21.4 |
| 54 | OpenAPI generated per request from zod | a hand-written document, embedded, whose structure a test compares with the TS document | Platform | §21 |
| 55 | OpenAPI text, the `/docs` title and MCP tool descriptions in Portuguese | English only: titles, summaries, descriptions, tag names and example values. Paths, fields, schemas, status codes, `operationId`s and tool names are unchanged | Product | §20.3, §21.2 |
| 56 | UI mostly, and docs, frontend guides and some comments and internal messages, in Brazilian Portuguese | code, comments, logs, tests and docs in English; UI in `en`, `pt-BR` and `es`, chosen by the browser's language or in the UI and saved in the browser; the PWA manifest in English; API, webhook, OpenAPI and MCP text in English only. Done in [#23](https://github.com/benalexb/zappaz-go/issues/23) | Product | §2.3, §24.7 |
| 57 | Portuguese text saved in messages that have none: albums, unavailable messages, and disappearing-message and block notices | the same placeholders in English in `text`, for API and webhook users; the UI ignores them and builds the text in its own language from `type`, `system` and `unavailable` ([#32](https://github.com/benalexb/zappaz-go/issues/32)) | Product | §13.4, §13.5 |
| 58 | Portuguese defaults where WhatsApp sent no value: the caption and name of a group invite, a list's button text and a button's label (an empty string for a template quick reply), plus a fixed caption for an ended live location | `null` (`text` is left out of webhooks), and `ended: true` in `location`; the UI supplies the default. Migration `00003` clears the values saved before, except the ones that are in the original message | Product | §13.4, §13.5, §13.7 |
| 59 | Error messages partly in Portuguese and shown in the UI as they came; generic codes such as `NOT_FOUND` for most situations; `/api/auth/*` errors without a `code`, or with an empty body | messages in English; a specific code for each situation that a person can act on; every error has a `code` and a `message`, `/api/auth/*` included; the UI translates the code. Statuses are unchanged | Product | §8.4, §9.4, Appendix B |
| 60 | Labels created, edited or deleted in another tab or through the API did not refresh an open tab: the `conversation-labels` event refetched the webhook list instead. Choosing labels for one conversation replaced all its links with the ones on screen | the event refreshes the session's label catalog, conversation lists and conversation details, in 1-second windows. The interface applies only the user's changes to the conversation's current links, as it did for a batch | Fix | §11.7, §14.8 |
| 61 | Contact picture lookup: a refusal from WhatsApp with 404 (no picture) or 401 (hidden) answered 503 `PROFILE_PICTURE_UNAVAILABLE` and stored nothing. TS accepted only 404, and looked for it in the Boom status, but Baileys puts the code in `data`. No answer in time, or an answer without a picture element or URL, was stored as "no picture" | 404 and 401 are "no picture": 200, `avatarUrl` cleared, `avatar_checked_at` stored, so the one-hour cache applies. No answer or an incomplete one is a failure: 503, nothing stored ([#37](https://github.com/benalexb/zappaz-go/issues/37)) | Fix | §14.8 |
| 62 | Archiving a disconnected session kept its login, messages and media, and a cleanup failure while archiving was ignored | archiving always deletes them; a cleanup failure is returned and the session is not archived ([#37](https://github.com/benalexb/zappaz-go/issues/37)) | Fix | §12.7, §14.10 |
| 63 | The MCP tool `delete_message` answered `{"status":"success"}` when the message was not found or WhatsApp did not confirm the deletion | an error result with the reason. HTTP still answers `deleted: null` ([#37](https://github.com/benalexb/zappaz-go/issues/37)) | Fix | §15.6, §20.3 |
| 64 | Message lists: an empty `before` next to an `after` cursor returned the oldest messages and ignored the cursor | an empty cursor counts as not sent, so `after` applies | Fix | §14.7 |
| 65 | Session list: ordered by name only, so with repeated names a session could be on two pages and another on none. The web app read only the first 100 sessions | ordered by name, then `id`; the web app reads every page ([#52](https://github.com/benalexb/zappaz-go/issues/52)) | Fix | §14.10, §19.2 |
| 66 | Media library and PDF viewer: Chrome can report in one call that an element was hidden and is now visible. The interface read only the first report, so scrolling to the end of the library sometimes loaded nothing, and a PDF page could stay blank | the interface reads the last report, which is the current state | Fix | §24 |
| 67 | Every authorization check of an open WebSocket counted as a request of its API key: each refresh, once more per subscribed session, and each event. The count never reset while the socket was open, so the server closed the socket or revoked subscriptions, and HTTP calls with the key got 429 | only the handshake counts. Later checks read the current key and owner without counting, and being over the limit does not affect an open socket ([#59](https://github.com/benalexb/zappaz-go/issues/59)) | Fix | §9.3, §11.4 |
| 68 | The server listened after it had started every stored session, all at once | it listens after it has loaded them. They connect in the background, four at a time, and are `connecting` until their turn; a connect does not wait for the turn. A connection has 20 s to open. Deleting a session disables it first, so that no connect can start meanwhile. A client that is logged out, deleted or stopped while its first attempt fails does not reconnect ([#60](https://github.com/benalexb/zappaz-go/issues/60)) | Perf | §12.5, §12.16, §14.10, §22.3 |
| 69 | MCP argument errors: the library checked the arguments before the tool ran, with rules and sentences that the advertised schema does not have. It listed unknown keys and webhook headers in the order they were sent. `arguments` that is not an object was a JSON-RPC error (`-32602`) with the zod issues as JSON | the same text and paths ([#61](https://github.com/benalexb/zappaz-go/issues/61)), except: the session's access and connection are checked first, and so is the answer when both are wrong; the rules missing from the schema are checked after it, so their problems come once the others are fixed, and some sentences are the generic ones of the schema; the text has limits (20 problems, 20 unknown keys in one, 100 characters of a name), and TS lists everything; `1e400` for an argument that is not a number is `received number`, not `received Infinity`; an array sent for a string has only the type problem, and TS adds one about its length, such as `Too small: expected array to have >=1 items` for `[]`; a header value with a line break is `invalid webhook header value`, not `Invalid input`; unknown keys and headers are sorted by name; a non-object is an error result like any other argument problem. With protocol version `2026-07-28`, the Go SDK refuses a number such as `1e400` with HTTP 400 before the tool | Platform | §20.3 |
| 70 | After WhatsApp ended a login with 402, 403 or 406, the history batches already received were still stored. Every connect started the history progress from zero, also for the same login | the waiting batches are deleted with the login, as on a logout. The progress starts from zero only with a new login ([#65](https://github.com/benalexb/zappaz-go/issues/65)) | Fix | §12.10 |
| 71 | Open WebSocket, when the database failed during an access check: the periodic check closed the socket as if the credentials were revoked. A handshake that could not read the login answered `UNAUTHORIZED`, so the web app deleted the unsent drafts and did not connect again. An event whose check failed was dropped without a signal | the socket stays, and the check is repeated at the next interval. The event is withheld, and `app.resync` makes the web app reload after the first periodic check that works. Such a handshake answers `RATE_LIMITED`, and the web app tries again. Only a definite answer revokes ([#66](https://github.com/benalexb/zappaz-go/issues/66)) | Fix | §11.2, §11.4, §11.7 |
| 72 | Two updates of one session at the same time could reach the row and the running session in a different order. An enable during the logout of a disable left a session that was stored as enabled and did not run | updates of one session run one after another, and the running session is matched with the row whenever a commit fails or another call can have interfered. A create whose commit fails but was stored answers with the session ([#67](https://github.com/benalexb/zappaz-go/issues/67)) | Fix | §14.10 |
| 73 | A delete did not wait for a running logout. Both used the same client, so it was logged out and closed twice | a logout, disable, archive and delete of one session run one after the other, and only one of them uses the client. A delete waits even when its request has ended, and then tries again to delete a login that the other one could not ([#68](https://github.com/benalexb/zappaz-go/issues/68)) | Fix | §12.7 |
| 74 | After the retention job, the live event of every affected conversation had `lastMessage: null`, even when newer messages were left. The web app hides such a conversation until the next message or reload | the event carries the newest message that is left, and `null` only when none is ([#69](https://github.com/benalexb/zappaz-go/issues/69)) | Fix | §11.8, §22.2 |
| 75 | Each open tab took one of the user's four work slots for every chat change. With three or more tabs, a few messages at once lost events, and the resync that followed could be refused too | chat changes wait in one queue per session and take no slot ([#69](https://github.com/benalexb/zappaz-go/issues/69)) | Fix | §11.6, §11.8 |
| 76 | On a resync the web app dropped the live messages before it had the new pages, and did not get them back when the request failed. It also refetched the media library for every event, and added every imported message to the open conversation | live messages stay until the pages have loaded, and what is on the screen and failed for the moment is asked for again. The library refreshes at most once per second, and an import refetches the loaded pages ([#69](https://github.com/benalexb/zappaz-go/issues/69)) | Fix | §11.7 |
| 77 | A history batch that could not be downloaded, or that was waiting when the server stopped, was lost without a message, and the import could stay on "waiting". One that could not be stored because the database was away for a moment was lost with an error | the notification is stored as soon as it arrives. A failure that can pass is tried again for about 10 minutes, a final one is shown as a failed import, and a restart goes on with the batches that are left ([#76](https://github.com/benalexb/zappaz-go/issues/76)) | Fix | §12.10 |
| 78 | A NUL character in a message or a name, which any contact can send, made PostgreSQL refuse it. A live message was lost, and so was the rest of a history batch, after any error that was not an identity conflict | the text is stored with U+FFFD in place of the NUL; only an identifier with one is refused. An item of a history batch that is refused for good costs only that item, and the import still shows as failed ([#78](https://github.com/benalexb/zappaz-go/issues/78)) | Fix | §12.9, §12.10, §14.2 |
| 79 | An edit dropped the mentions of the message, and the edit call had no field for them. An identifier that ends in `@bot`, such as the one of Meta AI, became a phone number, so a list read from a message could not be sent back | an edit keeps the mentions, except the ones whose `@number` it removes from the text. The optional `mentions` replaces them, in REST, in the chat route and in the MCP tool `edit_message` ([#84](https://github.com/benalexb/zappaz-go/issues/84)). A `@bot` identifier stays as it is, also as a recipient | Fix | §12.14, §15.6, §20.3 |
| 81 | The web app and its routes left out groups, and the chat routes had no `mentions` | groups are listed while `ignoreGroups` is off, with name, history, live messages, unread count, sends and deletion. `GET …/conversations/{conversationId}/members` lists the members, and the chat text and media routes accept `mentions`. An edit or a deletion from WhatsApp is applied only for the author of the message or, for a deletion, a group admin; before, any member could change any message ([#85](https://github.com/benalexb/zappaz-go/issues/85)) | Fix | §14.2, §14.7, §15.8, §16.5 |
| 82 | One message with a value that the web app's schemas refuse, such as a link preview to port 99999 or a latitude of 91, made its page of messages or of conversations fail to load. Any contact could send one | the value is left out and the message stays, also for stored messages. The web app skips an entry that it still cannot read ([#75](https://github.com/benalexb/zappaz-go/issues/75)) | Fix | §14.5 |
| 83 | A send did not check whether the phone number has WhatsApp. whatsmeow does, and the Go port answered 500 "Internal server error" | 400 `RECIPIENT_NOT_ON_WHATSAPP`, also for a group invite, block and unblock. The web chat says why a request was refused, and marks as unconfirmed only what may have been sent ([#94](https://github.com/benalexb/zappaz-go/issues/94)) | Fix | §12.15, §15.1, §15.8 |
| 84 | A send, block or `is-on-whatsapp` used only one form of a Brazilian, Mexican or Argentine number that can be written with and without an extra digit, so it failed for an account that WhatsApp knows by the other form | WhatsApp is asked for both forms, and the one that has the account is used. The chat takes that number ([#96](https://github.com/benalexb/zappaz-go/issues/96)) | Fix | §12.14, §12.15, §14.1, §15.1 |
| 85 | Two servers on one database, as during a deployment that starts the new one first, both connected the sessions and took them from each other until the old one had stopped. Go did not reconnect after the 440 (entry 19), but the old server stored `close` for sessions that were connected | the new server connects them only after the old one has stopped. A change of a session waits for that, up to 30 s, then 503 `SERVER_STARTING`. The stored status is compared with the connection every minute | Fix | §12.16, §22.2 |
| 87 | A logout deleted the messages, and the history import of the next login gave them new record and media IDs, so links that another app had saved stopped working | they get their old IDs back | Fix | §14.3, §22.2 |
| 88 | Messages from before the history that WhatsApp sends at the login could not be had, and an attachment without a download path failed without asking the phone | the phone is asked for older messages, 50 at a time, and for a new path | Product | §12.10, §12.13 |
| 89 | `/mcp` always needed `x-zappaz-preset`, which Claude on the web can only send with Anthropic's approval, and refused the Origin `https://claude.ai` | an API key restricted to one session is enough by itself, and that exact Origin is accepted on `/mcp` ([#124](https://github.com/benalexb/zappaz-go/issues/124)) | Product | §20.1, §20.2 |
| 90 | MCP read only stored group messages | `list_conversations` and `list_messages` read every chat that the web app lists, in a short form ([#125](https://github.com/benalexb/zappaz-go/issues/125)) | Product | §20.3 |
| 91 | MCP could not search the messages, and the web app cannot either | `search_messages` finds a text in all chats or in one, without looking at case or accents ([#126](https://github.com/benalexb/zappaz-go/issues/126)) | Product | §20.3 |
| 92 | MCP could not open the file of a message | `get_message_media` shows photos and stickers and returns text files ([#127](https://github.com/benalexb/zappaz-go/issues/127)) | Product | §20.3 |
| 93 | MCP could not ask the phone for older messages, or change the contacts, labels and read state of Zappaz | `fetch_older_messages`, `mark_conversation`, `list_labels`, `set_conversation_labels`, `list_contacts` and `save_contact`, and `list_conversations` filters by label ([#128](https://github.com/benalexb/zappaz-go/issues/128)) | Product | §20.3 |
| 94 | Neither the API nor MCP could send a reaction | `PUT …/message/{messageId}/reaction` and `send_reaction`. The webhooks get it as `messages.reaction` ([#129](https://github.com/benalexb/zappaz-go/issues/129)) | Product | §15.6, §20.3 |
| 95 | Only API keys and the login cookie authenticated a request | OAuth connections for ChatGPT and Claude, each for one user and one session, with codes, access tokens and refresh tokens ([#119](https://github.com/benalexb/zappaz-go/issues/119)) | Product | §9.8 |
| 96 | — | The page `/oauth/authorize`, where a person allows an app, and **Connected apps** on the API keys page ([#120](https://github.com/benalexb/zappaz-go/issues/120), [#122](https://github.com/benalexb/zappaz-go/issues/122)) | Product | §9.4, §9.8 |
| 97 | `/mcp` answered 400 "Invalid MCP preset" to a request without credentials | 401 that leads to the sign-in. A bearer token gets the `session` preset without the webhook tools, and `https://chatgpt.com` is an allowed Origin ([#121](https://github.com/benalexb/zappaz-go/issues/121)) | Product | §9.8, §20.1, §20.2 |
| 98 | MCP gave no way to get the bytes of a file, and only described a PDF | `create_media_download` makes a link to one file for 5 minutes and 3 downloads, `GET /api/mcp/download/{token}`. `get_message_media` returns the text of a PDF ([#143](https://github.com/benalexb/zappaz-go/issues/143)) | Product | §16.6, §20.3 |
| 99 | MCP could send a file only from a public URL or as base64 | `create_media_upload` gives a one-time link for `PUT`, and the media send tools take the file as `upload:<id>` ([#142](https://github.com/benalexb/zappaz-go/issues/142)) | Product | §20.3 |
| 100 | — | **AI providers** on the Account page: OpenRouter, OpenAI, Anthropic and compatible services with the user's own key, encrypted in the database ([#137](https://github.com/benalexb/zappaz-go/issues/137)) | Product | §9.9 |
| 101 | A connect during a logout answered 200 without a QR code after 30 s in Go. zappaz-lite was not checked | the connect waits for the logout, 30 s at most, and then connects, or answers 503 `SESSION_LOGGING_OUT` ([#113](https://github.com/benalexb/zappaz-go/issues/113)) | Fix | §12.7 |
| 102 | A paired session whose first connection failed stayed closed in Go. zappaz-lite was not checked | it dials again after 1, 2, 4, 8, 16 and 32 min and then each hour, up to 10 times ([#114](https://github.com/benalexb/zappaz-go/issues/114)). A `ConnectFailure` still ends the connection | Fix | §12.7, §12.16 |
| 103 | One script that does not load leaves a blank page. The Go version had it too | the failed page or part of the chat shows a message and a reload button, and the rest goes on. A failed start also shows a message ([#155](https://github.com/benalexb/zappaz-go/issues/155)). A reload recovers in WebKit too ([#157](https://github.com/benalexb/zappaz-go/issues/157)) | Fix | — |
| 104 | — | Received text messages can be read in another language, for each user and chat, with the user's own AI provider ([#138](https://github.com/benalexb/zappaz-go/issues/138)) | Product | §9.10, §11.7 |
| 105 | — | **Connect with OpenRouter** gets a key without copying one ([#140](https://github.com/benalexb/zappaz-go/issues/140)) | Product | §9.9 |
| 106 | — | What a user writes can be sent in the language of the other person, after a preview, for each user and chat ([#139](https://github.com/benalexb/zappaz-go/issues/139)) | Product | §9.10, §11.7 |
| 107 | — | A voice message can be turned into text on request, with the user's own AI provider, and then be translated ([#141](https://github.com/benalexb/zappaz-go/issues/141)) | Product | §9.10, §16.6 |
| 108 | MCP only described a voice message | `transcribe_voice_message` returns what is said, through the AI provider of the caller ([#143](https://github.com/benalexb/zappaz-go/issues/143)) | Product | §9.10, §20.3 |
| 109 | Emojis only through the picker | `:` and a name insert one while writing ([#176](https://github.com/benalexb/zappaz-go/issues/176)) | Product | — |

Where §6's shorter error sentences differ from zappaz-lite, the startup text follows the TypeScript server. Those choices are in `docs/DECISIONS.md`, not in the table above.

---

## 30. Risks, mitigations and defaults for open questions

| Risk | Impact | Mitigation and default |
|---|---|---|
| **WhatsApp protocol changes** or the server rejecting the client version (`*events.ClientOutdated`, status 405) | Sessions cannot connect | whatsmeow is pinned (§5). Upgrade procedure: `go get go.mau.fi/whatsmeow@<new commit>`, `go mod tidy`, fix compile errors using whatsmeow's commit log, run `go test -race ./...` and the manual pairing and messaging steps of §26.6 on a test phone, record the bump in `docs/DECISIONS.md`. The engine logs `WhatsApp rejected the client version; update whatsmeow` (§12.7) so the cause is obvious. |
| **whatsmeow API drift** between the plan and what you have | Compile errors in code copied from the plan | Every whatsmeow call here was compiled against the pinned commit (Appendix C). If a name fails, check `go.mod` first; never "fix" it by guessing a different API. |
| **Account bans** (WhatsApp's terms do not allow unofficial clients) | A paired number can be banned | Same exposure as TS (Baileys is unofficial too). Test only with test numbers. Keep TS's typing delays (§15.5); add no bulk-messaging features. `*events.TemporaryBan` is surfaced (§12.7). |
| **Passkey pairing** (WhatsApp may ask the companion to confirm pairing with the phone's passkey) | Pairing fails for such accounts | Not supported (§1.2): the engine ends pairing with `reason: "passkey_required"` (§12.6) and logs a warning. Supporting it needs a WebAuthn flow in the browser plus `cli.SendPasskeyResponse`; leave it for a later decision. |
| **`SetStatusMessage` semantics.** whatsmeow's `SetStatusMessage` sets the About text, which is what TS's "profile status (about)" endpoint changed through Baileys | If WhatsApp changes the About/status model, the endpoint may change the wrong field | Keep the endpoint's wording ("Profile status (about) updated"). Verify it on a test phone in M10: the About text in the phone's profile changes. If it does not, record it in §29 and `docs/DECISIONS.md` rather than inventing another API. |
| **History sync memory.** `DownloadHistorySync` loads and inflates each history batch into one protobuf; large accounts send many big chunks | Memory spikes during the first sync with `syncFullHistory` | `syncFullHistory` defaults to `false` (TS default). One worker per session downloads a chunk only after the previous one is imported (§12.10), and a second worker does the same for the small batches of older messages on request, so only one large chunk is in memory per session. Set `GOMEMLIMIT` in Docker to about 80% of the container limit (document it in `docs/deployment.md`). If spikes remain a problem, let the workers of all sessions share a semaphore for the download and the import. |
| **ffmpeg** missing or slow | Voice recordings from the browser, video thumbnails and audio durations fail | The Docker image ships ffmpeg. Missing binary → 503 for voice (TS parity) and skipped thumbnails/durations elsewhere; a 30 s timeout with `SIGKILL` bounds every run; the media semaphore bounds concurrency (§16.6, §16.8). |
| **Advisory-lock contention** on very busy sessions | Slower writes | Same design as TS (one lock per session). Keep transactions short: no network I/O inside them (§12.16). Measure in the M12 load test before optimizing. |
| **Frontend contract drift** | UI breaks on a field rename | §26.4 golden contracts validated by the real zod schemas in CI. |
| **Scalar from a CDN** | `/docs` breaks offline or if the CDN changes | Pinned version with SRI (§21.4). `/docs` is a convenience; `/openapi.json` works without the CDN. |
| **Single instance** | No horizontal scaling | Accepted (§1.2): in-memory budgets, one WhatsApp socket per session and process-local pub/sub. Do not run two replicas against one database: two processes would both connect the same devices. Document this in `docs/deployment.md`. |

**Defaults for open questions.** When the plan and TS are both silent, choose in this order: (1) what keeps the frontend working unchanged, (2) what TS's tests imply, (3) the simplest secure behaviour. Record the choice in `docs/DECISIONS.md` with the date and the section it touches. Never block on a question you can answer this way; flag it in `docs/PROGRESS.md` for human review instead.

---

## Appendix A: TypeScript to Go file map

Paths on the left are relative to zappaz-lite `server/src/` unless they start with `src/` (frontend) or `server/prisma`. "—" means the file has no Go counterpart.

**Entry points and platform**

| TS | Go |
|---|---|
| `app.ts` | `cmd/zappaz/main.go`, `internal/app` (§22.3, §25.1) |
| `create-app.ts` | `internal/httpapi` router assembly and global middleware (§8.2) |
| `config.ts`, `config-schema.ts`, `lib/app-url.ts` | `internal/config` (§6) |
| `common/errors/*.ts`, `services/errors.ts` | `internal/apperr` (§8.3, Appendix B) |
| `common/http/error-handler.ts`, `common/http/not-found-handler.ts` | `internal/httpapi/errors.go` (§8.4) |
| `common/pagination.ts` | `internal/validate/page.go` (string `page`/`pageSize`, §8.4) |
| `common/schema.ts` | `internal/sessions/schema.go` (session config and signature schemas; `DEFAULT_CLIENT_CONN_NAME = "ZappaZ"`) |
| `common/webhook-headers.ts` | `internal/webhooks/headers.go` (§17.2) |
| `middleware/access-log.ts`, `cors.ts`, `private-response.ts`, `rate-limiter.ts`, `request-limits.ts`, `security-headers.ts`, `lib/client-ip.ts`, `lib/ttl-cache-store.ts` | `internal/httpapi/middleware/*` (§8.2–§8.9) |
| `middleware/auth.ts`, `middleware/role.ts`, `middleware/session.ts` | `internal/auth/guards.go` (§9.6) and `internal/mcpserver/access.go` (`requireMcpAccess`, §20.2) |
| `lib/logger.ts`, `lib/log-sanitizer.ts` | `internal/logging` (§23) |
| `lib/path.ts` | — (the SPA is embedded, §8.10) |
| `lib/utils.ts` | split: scheduled tasks → `internal/jobs` (§22); `isUrl`/`isBase64`/`getBase64Buffer`/`urlToBase64` → `internal/outbound/mediasource.go` (§18.4, §15.7); MIME helpers and `getFileName` → `internal/media/mimeext.go` (§15.7, §16.3); geocoding → `internal/outbound/geocode.go` (§15.9); `waitUntil` → `Engine.WaitForQR` (§12.6); `sleep` → `select` on a timer |

**Database and accounts**

| TS | Go |
|---|---|
| `server/prisma/schema.prisma`, `server/prisma/migrations/20261109222113_init` | `internal/db/migrations/00001_init.sql` (§7.2) |
| `db/prisma.ts` | `internal/db` (§7.3) |
| `db/initialize-admin.ts`, `db/create-admin.ts`, `db/utils.ts` | `internal/auth/bootstrap.go`, `cmd/zappaz` `create-admin` (§9.7); password hashing in `internal/auth/password.go` (§9.1) |
| `db/seed.ts`, `db/seed-config.ts` | — (a destructive dev reset; not ported. `create-admin` and a fresh database cover it) |
| `lib/auth.ts`, `modules/auth/route.ts` | `internal/auth` (`sessions.go`, `cookie.go`, `apikeys.go`, `router.go`, §9.2–§9.4) |
| `lib/auth-policy.ts` | `internal/auth/policy.go` (§9.4 remove-user, last admin) |
| `lib/api-key-scope.ts` | `internal/auth/scope.go` (§9.3) |

**Events and realtime**

| TS | Go |
|---|---|
| `lib/pub-sub.ts`, `lib/app-events.ts`, `lib/chat-events.ts`, `lib/webhook-log-events.ts` | `internal/events` (§10) |
| `realtime/server.ts`, `realtime/handlers.ts`, `realtime/types.ts` | `internal/realtime/{server,socket,protocol,handlers}.go` (§11.1–§11.3, §11.6) |
| `realtime/limits.ts` | `internal/realtime/budget.go` (§11.5) |
| `realtime/publisher.ts`, `realtime/app-publisher.ts`, `realtime/logs.ts`, `lib/webhook-log-publisher.ts` | `internal/realtime/publish_*.go` (§11.8) |
| `realtime/reconciliation.ts` | `internal/realtime/resync.go` (§11.6 saturation policy) |
| `src/atoms/realtime-{app,chat,logs}.ts` (frontend) | unchanged except the import line (§24.3) |
| `socket.io-client` (frontend dependency) | `web/src/lib/realtime-socket.ts` (§24.3) |
| `src/lib/auth-client.ts` (frontend) | rewritten in place (§24.4) |

**WhatsApp engine and normalization**

| TS | Go |
|---|---|
| `services/whatsapp.ts` | `internal/wa/engine.go` (§12.2, §12.16) |
| `lib/whatsapp-session.ts` | `internal/wa/{runtime,client,pairing,lifecycle,handlers,send,actions,calls}.go` (§12.3–§12.15, §15) |
| `lib/baileys-auth-state.ts` | — (whatsmeow `sqlstore`, §12.4) |
| `lib/chat-history-sync.ts` | `internal/wa/history.go` (§12.10) |
| `lib/chat-presence.ts` | `internal/wa/presence.go` (§12.11) |
| `lib/whatsapp-media-download.ts` | `internal/wa/media.go` (§12.13) |
| `lib/jid-creator.ts`, `lib/phone-number-formatter.ts`, `lib/whatsapp-contact-identity.ts` | `internal/wa/jidutil` (§12.14) |
| `lib/whatsapp-event-normalizer.ts` | `internal/wa/normalize` (§13.2–§13.6, §13.11) |
| `lib/whatsapp-interactive.ts` | `internal/wa/normalize/interactive.go` (§13.7) |
| `lib/whatsapp-poll.ts` | `internal/wa/normalize/poll.go` (§13.8) |
| `lib/vcard.ts` | `internal/wa/normalize/vcard.go` (parse, §13.9) and `internal/wa/send/vcard.go` (build, §15.9) |
| `lib/chat-thumbnail.ts`, `lib/chat-link-preview.ts` | `internal/wa/normalize/{thumbnail,linkpreview}.go` (§13.10) |
| `lib/webhook-message.ts` | `internal/wa/normalize/webhook.go` (§13.12) |
| `lib/message-signature.ts` | `internal/wa/send/signature.go` (§15.3) |

**Chat**

| TS | Go |
|---|---|
| `lib/chat-store.ts` | `internal/chat/store.go` (§14.2, §14.3) |
| `lib/chat-identity.ts` | `internal/chat/identity.go` (§14.1) |
| `lib/chat-contract.ts`, `lib/chat-dto.ts` | `internal/chat/{types,dto}.go` (§14.5) |
| `lib/chat-cursor.ts` | `internal/chat/cursor.go` (§14.6) |
| `lib/chat-contact-enrichment.ts` | `internal/chat/enrichment.go` (§14.2 `EnrichContactPhones`) |
| `lib/chat-retention.ts` | `internal/chat/retention.go` (§22.2) |
| `modules/conversations/*`, `modules/conversation-messages/*` (except below), `modules/contacts/*`, `modules/conversation-labels/*`, `modules/quick-messages/*`, `modules/chat-library/*` | `internal/chat/handlers_*.go` (§14.7, §14.8, §19.6) |
| `modules/conversation-messages/send-service.ts` | `internal/chat/send.go` (§15.8) |
| `modules/conversation-messages/voice-audio.ts` | `internal/media/voice.go` (`EncodeVoice`, §15.8) |

**Sessions, sending and WhatsApp REST**

| TS | Go |
|---|---|
| `modules/sessions/*` (incl. `public-session.ts`) | `internal/sessions` (§14.10, §19.2) |
| `lib/session-deletion.ts` | `internal/sessions/cleanup.go` (§14.10) |
| `modules/send-message-history/*` | `internal/sessions/history.go` (§14.10) |
| `modules/whatsapp-messages/*` (incl. `edit-service.ts`, `query-service.ts`) | `internal/waapi/messages.go` (§15, §19.4) |
| `modules/whatsapp-actions/*`, `modules/whatsapp-groups/*`, `modules/whatsapp-privacy/*` | `internal/waapi/{actions,groups,privacy}.go` (§12.15, §19.5) |

**Media, outbound and webhooks**

| TS | Go |
|---|---|
| `lib/media-storage.ts` | `internal/media/storage_{fs,s3}.go`, `internal/media/key.go` (§16.2) |
| `lib/chat-media.ts` | `internal/media/retrieve.go` (§16.5) |
| `lib/chat-media-lock.ts` | `internal/media/lock.go` (§16.4) |
| `lib/chat-media-response.ts` | `internal/media/serve.go` (§16.9) |
| `lib/generate-thumb.ts` | `internal/media/thumb.go` (§16.6) |
| `lib/media-cleanup.ts`, `lib/conversation-media-cleanup.ts` | `internal/media/cleanup.go` (§16.7) |
| `lib/resource-limit.ts` | `internal/limits` (§16.8) |
| `modules/media/*` | `internal/waapi/media.go` (§19) |
| `lib/outbound-policy.ts`, `lib/axios-instance.ts` | `internal/outbound/{policy,dialer,client}.go` (§18.1–§18.3) |
| `lib/outbound-link-preview.ts` | `internal/outbound/linkpreview.go` (§15.3) |
| `modules/webhooks/*`, `modules/global-webhooks/*` | `internal/webhooks` (§17) |

**MCP, docs and frontend serving**

| TS | Go |
|---|---|
| `modules/mcp/*` | `internal/mcpserver` (§20) |
| `modules/docs/*` | `internal/openapi` (embedded document, Scalar page; §21) |
| `modules/frontend/route.ts` | `internal/web` (§8.10) |

---

## Appendix B: Error code catalog

`apperr.Code` constants (TS `common/errors/error-codes.ts`, with the additions of §29.7 entry 59). The table gives each code's usual status and the main messages; the exact message for every situation is in the section that defines the behaviour. To check completeness, grep TS for `new [A-Za-z]+Error(` and `new AppError(`: every situation there must exist in Go, with the same status.

Messages are in English. The UI shows its own text for each code (`errors.codes` in `web/src/locales/`), so a new code needs a text in the three languages. A client that matched `NOT_FOUND`, `BAD_REQUEST`, `CONFLICT` or `RATE_LIMITED` for one of the situations with a specific code must match the new one, or the status.

| Code | Status | Typical messages | Defined in |
|---|---|---|---|
| `VALIDATION_ERROR` | 400 | `Invalid request data` (with `issues`), `Invalid JSON in request body`, `Invalid data` (default), `Start and end date must be valid ISO 8601 dates`, `Failed to create group`, `Failed to send group invite`, `Failed to retrieve group invite code` | §8.4, §12.15, §14.10, §17.5 |
| `BAD_REQUEST` | 400 | `Invalid request` (default), `Start date must be before end date`, `Invalid pagination cursor`, `Outbound destination is not permitted`, `Invalid outbound URL`, MCP header errors (`Invalid MCP preset`, `Send x-zappaz-preset, or use an API key restricted to one session`, `x-zappaz-session-id is required`, `Use x-zappaz-session-id instead`, `Session header is not allowed for user preset`, `MCP batches are not supported`), contact errors (`Contact must have a phone-number WhatsApp JID`, `Contact URL must not contain line breaks`), access-denied display picture text | §9.6, §12.7, §12.15, §14.6, §15, §18, §20 |
| `UNAUTHORIZED` | 401 | `Unauthorized` (default), `Access denied`, `Invalid user`, `Invalid or expired API key`, `Invalid API key`, `Invalid API key scope` | §9.3, §9.6, §20.2 |
| `FORBIDDEN` | 403 | `Forbidden` (default), `Access denied`, `Scoped API keys cannot create sessions`, `API key is restricted to one session`, `Use the session MCP preset`, `Only administrators can enable or disable sessions`, `Only administrators can disable sessions`, `Only your own messages can be edited`, `Only your own messages can be deleted for everyone` | §9.6, §14.10, §15.6, §20.2 |
| `NOT_FOUND` | 404 | `Resource not found` (default; also unhandled `pgx.ErrNoRows`), `Media not found`, `Media unavailable or expired`, `Group not found`, `Display picture not found` | §14, §16, §12.15 |
| `ROUTE_NOT_FOUND` | 404 | `Route not found` (unknown path or method) | §8.2 |
| `CONFLICT` | 409 | `Conflict` (default), `A resource with the same unique fields already exists`, `WhatsApp does not take a reaction to this message`, `Zappaz cannot react in the announcement group of a community` | §8.4, §15.6 |
| `SESSION_NOT_ENABLED` | 400 in the route guards, 409 in the chat, 404 when retrying a webhook log | `Session not enabled`, `Session is disabled` | §9.6, §12.2, §15, §16.5 |
| `SESSION_NOT_CONNECTED` | 400 in the route guards, 409 in the chat (503 in one TS path; keep each call site's status) | `Session not connected`, `Session is disconnected` | §9.6, §12.2, §15, §16.5 |
| `AMBIGUOUS_MESSAGE_ID` | 409 | `AMBIGUOUS_MESSAGE_ID: specify the conversation` | §14.2, §15.4 |
| `CONTACT_IDENTITY_CONFLICT` | 409 | `Conflicting WhatsApp contact identifiers; existing history was preserved` | §14.1 |
| `MESSAGE_NOT_EDITABLE` | 409 | `Only existing text messages and text replies can be edited` | §15.6 |
| `RECIPIENT_NOT_ON_WHATSAPP` | 400 | `The recipient is not on WhatsApp` (sends, group invites, block and unblock) | §12.15, §15.1 |
| `MESSAGE_EDIT_FAILED` | 502 | `WhatsApp edit could not be confirmed; do not retry automatically` | §15.6 |
| `PHONE_NOT_RESPONDING` | 504 | `The phone did not answer. Open WhatsApp on the phone and try again.` | §12.10 |
| `MEDIA_UNAVAILABLE` | 404 | `Media is no longer available` | §16.5 |
| `PROFILE_PICTURE_UNAVAILABLE` | 503 | `Could not update the profile picture` | §14.8 (contact avatar refresh) |
| `STORAGE_UNAVAILABLE` | 503 | `Media storage is unavailable`, `Media storage configuration changed`, `Could not remove all the media of the session. Try again.` | §16.5, §14.10 |
| `SESSION_LOGGING_OUT` | 503 | `The session is still being logged out. Try again in a moment.` (a connect while the messages of the last login are being deleted) | §12.7 |
| `SERVER_STARTING` | 503 | `The server is still starting. Try again in a moment.` (changes of a session while the old server still runs) | §12.16 |
| `PAYLOAD_TOO_LARGE` | 413 | `Request body exceeds the configured request limit`, `Request body is too large`, `Upload body is too large`, `File exceeds N MiB`, `Media exceeds N MiB`, `Encoded voice note exceeds N MiB` | §8.5, §15.7, §15.8, §16.5 |
| `REQUEST_TIMEOUT` | 408, 503 | `Request body read timed out`, `The search took too long. Search in one chat, or in a shorter time` (503) | §8.5, §20.3 |
| `UNSUPPORTED_MEDIA_TYPE` | 415 | `File is empty`, `File bytes do not match media kind`, `Could not decode the audio recording`, `Audio encoding timed out` | §15.8 |
| `RANGE_NOT_SATISFIABLE` | 416 | adds `Content-Range: bytes */<size>` and `Cache-Control: private, no-store` | §8.3, §16.9 |
| `RATE_LIMITED` | 429 | `Too many requests` (default), `Rate limit exceeded. Blocked until <T>, five seconds.`, `API key rate limit exceeded`, `Resource capacity exceeded; retry later` | §8.9, §9.3, §16.8, §14.10, §17 |
| `UNTRUSTED_ORIGIN` | 403 | `Untrusted request origin` | §9.4, §9.6, §20.2 |
| `SESSION_NOT_FOUND` | 404; 401 in the route guards; 400 in session updates and actions | `Session not found`, `Unknown session` | §9.6, §14.10, §15, §17 |
| `SESSION_ALREADY_CONNECTED` | 400 | `Session is already connected` | §12.7 |
| `SESSION_LIMIT_REACHED` | 429 | `Maximum N sessions per user` (`SESSION_QUOTA_PER_USER`) | §14.10 |
| `CONVERSATION_NOT_FOUND` | 404 | `Conversation not found` | §14 |
| `CONVERSATION_EMPTY` | 404 | `The conversation has no messages` (marking it read or unread) | §14 |
| `MESSAGE_NOT_FOUND` | 404 | `Message not found`, `Quoted message not found` | §14, §15 |
| `CONTACT_NOT_FOUND` | 404 | `Contact not found`, `Contact with a conversation not found` | §14.8 |
| `CONTACT_PHONE_TAKEN` | 409 | `This phone number is already saved in the contacts of this session` | §14.8 |
| `LABEL_NOT_FOUND` | 404 | `Label not found`, `Label not found in this session` | §14.8 |
| `QUICK_MESSAGE_NOT_FOUND` | 404 | `Quick message not found` | §14.8 |
| `QUICK_COMMAND_TAKEN` | 409 | `A quick message with this command already exists in this session` | §14.8 |
| `SIGNATURE_NAME_REQUIRED` | 400 | `Enter a name to sign the message`, `Enter a name to turn on the signature` | §14.10, §15 |
| `WEBHOOK_NOT_FOUND` | 404 | `Webhook not found`, `Global webhook not found` | §17 |
| `WEBHOOK_LOG_NOT_FOUND` | 404 | `Webhook log not found`, `Webhook log not found or has no payload to retry` | §17 |
| `WEBHOOK_LIMIT_REACHED` | 429 | `Webhook quota exceeded (100 per user, 20 per session)`, `Maximum 50 global webhooks` | §17 |
| `LAST_ADMIN` | 409 | `The last administrator cannot be removed.` | §7.3, §9.4 |
| `SELF_DELETE` | 400 | `You cannot delete your own account.` | §9.4 |
| `USER_NOT_FOUND` | 404 | `User not found` | §9.4 |
| `USER_ALREADY_EXISTS_USE_ANOTHER_EMAIL` | 400 | `User already exists. Use another email.` | §9.4 |
| `INVALID_EMAIL` | 400 | `Invalid email` | §9.4 |
| `INVALID_EMAIL_OR_PASSWORD` | 401 | `Invalid email or password` | §9.4 |
| `INVALID_PASSWORD` | 400 | `Invalid password` | §9.4 |
| `BANNED_USER` | 403 | `You have been banned from this application. …` | §9.4 |
| `KEY_NOT_FOUND` | 404 | `API Key not found` | §9.4 |
| `OAUTH_APP_UNKNOWN` | 400 | `This app cannot connect with a sign-in. Use an API key` | §9.4 |
| `OAUTH_CONNECTION_NOT_FOUND` | 404 | `App connection not found` | §9.4 |
| `AI_CONNECTION_NOT_FOUND` | 404 | `AI connection not found` | §9.9 |
| `AI_CONNECTION_LIMIT_REACHED` | 409 | `An account can have at most 20 AI connections` | §9.9 |
| `AI_KEY_UNREADABLE` | 409 | `The stored key cannot be read any more; enter it again` | §9.9 |
| `AI_KEY_REFUSED` | 400 | `The AI provider does not accept this key` | §9.9 |
| `AI_NO_CREDIT` | 400 | `The account at the AI provider has no credit left or has reached its spending limit` | §9.9 |
| `AI_MODEL_NOT_FOUND` | 400 | `The AI provider does not know this model` | §9.9 |
| `AI_REQUEST_REFUSED` | 400 | `The AI provider refused the request` | §9.9 |
| `AI_RATE_LIMITED` | 429 | `The AI provider limits the number of requests; retry later` | §9.9 |
| `AI_BUSY` | 429 | `At most 4 tests, sign-ins and drafts of one user can run at once; retry later`, `At most 20 voice messages of one user can run or wait at once; retry later`, over MCP `2 voice messages of this user are already being transcribed; ask again when one is done` | §9.9, §9.10 |
| `AI_UNAVAILABLE` | 502 | `The AI provider did not answer or gave no usable answer` | §9.9 |
| `AI_ADDRESS_NOT_PERMITTED` | 400 | `The address of the AI provider is not public. A model on a local network does not work.` | §9.9 |
| `AI_SIGN_IN_EXPIRED` | 409 | `This sign-in at OpenRouter is no longer valid; start again` | §9.9 |
| `AI_NOT_CONNECTED` | 409 | `No AI provider is set up for translation` | §9.10 |
| `AI_TEXT_TOO_LONG` | — (in the `failures` of an answer) | — | §9.10 |
| `AI_NO_TRANSCRIPTION` | 409 | `No AI provider is set up for voice messages`, `Anthropic has no models for transcription`, `This connection has no model for transcription` | §9.9, §9.10 |
| `AI_AUDIO_TOO_LONG` | 400 | `The recording is longer than 15 minutes` | §9.10 |
| `INTERNAL_SERVER_ERROR` | 500 (502/503 at specific call sites) | `Internal server error` (generic), `Send result is uncertain; do not retry automatically`, `Sent message could not be confirmed in storage`, `WhatsApp deletion could not be confirmed` (502), `WhatsApp reaction could not be confirmed` (502), `Voice recording requires FFmpeg on the server` (503) | §8.4, §15.6, §15.8 |

The `/api/auth/*` router puts `code` and `message` at the top of the body for its own errors, without the envelope (§9.4).

---

## Appendix C: whatsmeow cheat sheet (verified)

Signatures printed with `go doc` from `go.mau.fi/whatsmeow@v0.0.0-20261130232652-189ca997a8a8`. Use them as written. The `waClient` interface of §26.3 is the subset of the `Client` methods below that the runtime calls.

**Construction and store** (`go.mau.fi/whatsmeow`, `…/store`, `…/store/sqlstore`, `…/util/log`)

```go
func sqlstore.NewWithDB(db *sql.DB, dialect string, log waLog.Logger) *sqlstore.Container   // dialect "postgres"
func (c *Container) Upgrade(ctx context.Context) error
func (c *Container) GetDevice(ctx context.Context, jid types.JID) (*store.Device, error)   // nil, nil when missing
func (c *Container) NewDevice() *store.Device
func (c *Container) GetAllDevices(ctx context.Context) ([]*store.Device, error)
func (device *store.Device) Delete(ctx context.Context) error
func (device *store.Device) GetClientPayload() *waWa6.ClientPayload
func whatsmeow.NewClient(deviceStore *store.Device, log waLog.Logger) *Client

type waLog.Logger interface { Warnf(msg string, args ...any); Errorf(…); Infof(…); Debugf(…); Sub(module string) Logger }
```

**Client fields set by the engine** (§12.5): `Store *store.Device`, `EnableAutoReconnect bool`, `InitialAutoReconnect bool`, `AutoReconnectErrors int`, `AutoReconnectHook func(error) bool`, `SynchronousAck bool`, `EnableDecryptedEventBuffer bool`, `UseRetryMessageStore bool`, `AutomaticMessageRerequestFromPhone bool`, `GetMessageForRetry func(requester, to types.JID, id types.MessageID) *waE2E.Message`, `GetClientPayload func() *waWa6.ClientPayload`, `ManualHistorySyncDownload bool`.

**Connection and pairing**

```go
func (cli *Client) Connect() error
func (cli *Client) Disconnect()
func (cli *Client) Logout(ctx context.Context) error
func (cli *Client) GetQRChannel(ctx context.Context) (<-chan QRChannelItem, error)  // call before Connect
type QRChannelItem struct { Event string; Error error; Code string; Timeout time.Duration; PasskeyRequest *events.PairPasskeyRequest; … }
// Event values: QRChannelEventCode, QRChannelEventError; sentinel items: QRChannelSuccess, QRChannelTimeout,
// QRChannelClientOutdated, QRChannelScannedWithoutMultidevice, QRChannelErrUnexpectedEvent
// Errors: ErrQRStoreContainsID, ErrQRAlreadyConnected
func (cli *Client) AddEventHandlerWithSuccessStatus(handler EventHandlerWithSuccessStatus) uint32  // func(evt any) bool
func (cli *Client) AddEventHandler(handler EventHandler) uint32
func (cli *Client) SetMediaHTTPClient(h *http.Client)
```

**Sending and message building**

```go
func (cli *Client) SendMessage(ctx context.Context, to types.JID, message *waE2E.Message, extra ...SendRequestExtra) (resp SendResponse, err error)
type SendResponse struct { Timestamp time.Time; ID types.MessageID; ServerID types.MessageServerID; DebugTimings MessageDebugTimings; Sender types.JID; Chat types.JID }
type SendRequestExtra struct { ID types.MessageID; InlineBotJID types.JID; Peer bool; Timeout time.Duration; MediaHandle string; Meta *types.MsgMetaInfo; AdditionalNodes *[]waBinary.Node; CheckPermissions bool }
func (cli *Client) GenerateMessageID() types.MessageID
func (cli *Client) BuildEdit(chat types.JID, id types.MessageID, newContent *waE2E.Message) *waE2E.Message
func (cli *Client) BuildRevoke(chat, sender types.JID, id types.MessageID) *waE2E.Message   // §15.6 builds the revoke from the stored key instead
func (cli *Client) Upload(ctx context.Context, plaintext []byte, appInfo MediaType) (resp UploadResponse, err error)
type UploadResponse struct { URL, DirectPath, Handle, ObjectID string; MediaKey, FileEncSHA256, FileSHA256 []byte; FileLength uint64 }
// MediaType values: MediaImage, MediaVideo, MediaAudio, MediaDocument
// Send errors: ErrNotConnected, ErrNotLoggedIn, ErrClientIsNil (→ 409 SESSION_NOT_CONNECTED, §15.1)
```

**Receiving, decryption and media**

```go
type events.Message struct { Info types.MessageInfo; Message *waE2E.Message; IsEphemeral, IsViewOnce, IsDocumentWithCaption, IsEdit, … bool; SourceWebMsg *waWeb.WebMessageInfo; UnavailableRequestID types.MessageID; RetryCount int; RawMessage *waE2E.Message; … }
type types.MessageInfo struct { types.MessageSource; ID types.MessageID; ServerID; Type string; PushName string; Timestamp time.Time; Category string; Multicast bool; MediaType string; Edit types.EditAttribute; … }
type types.MessageSource struct { Chat, Sender types.JID; IsFromMe, IsGroup bool; AddressingMode types.AddressingMode; SenderAlt, RecipientAlt types.JID; BroadcastListOwner types.JID; … }
func (cli *Client) ParseWebMessage(chatJID types.JID, webMsg *waWeb.WebMessageInfo) (*events.Message, error)   // history sync
func (cli *Client) DecryptPollVote(ctx context.Context, vote *events.Message) (*waE2E.PollVoteMessage, error)
func (cli *Client) DecryptReaction(ctx context.Context, reaction *events.Message) (*waE2E.ReactionMessage, error)
func (cli *Client) DownloadToFile(ctx context.Context, msg DownloadableMessage, file File) error   // File = *os.File works
// Download errors: ErrMediaDownloadFailedWith403, ErrMediaDownloadFailedWith404, ErrMediaDownloadFailedWith410
func (cli *Client) SendMediaRetryReceipt(ctx context.Context, message *types.MessageInfo, mediaKey []byte) error
func whatsmeow.DecryptMediaRetryNotification(evt *events.MediaRetry, mediaKey []byte) (*waMmsRetry.MediaRetryNotification, error)
func (cli *Client) DownloadHistorySync(ctx context.Context, notif *waE2E.HistorySyncNotification, synchronousStorage bool) (*waHistorySync.HistorySync, error)  // only with ManualHistorySyncDownload
func (cli *Client) DeleteMedia(ctx context.Context, appInfo MediaType, directPath string, encFileHash []byte, encHandle string) error
// Other statuses of a media server: DownloadHTTPError{*http.Response}
```

**Presence**

```go
func (cli *Client) SendPresence(ctx context.Context, state types.Presence) error
func (cli *Client) SendChatPresence(ctx context.Context, jid types.JID, state types.ChatPresence, media types.ChatPresenceMedia) error
// types.ChatPresenceComposing, types.ChatPresencePaused; types.ChatPresenceMediaText, types.ChatPresenceMediaAudio
func (cli *Client) SubscribePresence(ctx context.Context, jid types.JID) error
```

**Users, groups, privacy and profile** (§12.15)

```go
func (cli *Client) IsOnWhatsApp(ctx context.Context, phones []string) ([]types.IsOnWhatsAppResponse, error)
func (cli *Client) GetUserInfo(ctx context.Context, jids []types.JID) (map[types.JID]types.UserInfo, error)
func (cli *Client) GetUserDevices(ctx context.Context, jids []types.JID) ([]types.JID, error)
func (cli *Client) GetProfilePictureInfo(ctx context.Context, jid types.JID, params *GetProfilePictureParams) (*types.ProfilePictureInfo, error)
type GetProfilePictureParams struct { Preview bool; ExistingID string; IsCommunity bool; CommonGID types.JID; InviteCode string; PersonaID string }
func (cli *Client) GetJoinedGroups(ctx context.Context) ([]*types.GroupInfo, error)
func (cli *Client) GetGroupInfo(ctx context.Context, jid types.JID) (*types.GroupInfo, error)
func (cli *Client) CreateGroup(ctx context.Context, req ReqCreateGroup) (*types.GroupInfo, error)
type ReqCreateGroup struct { Name string /* ≤ 25 chars */; Participants []types.JID; types.GroupEphemeral; types.GroupAnnounce; types.GroupLocked; types.GroupMembershipApprovalMode; MemberAddMode types.GroupMemberAddMode; … }
func (cli *Client) UpdateGroupParticipants(ctx context.Context, jid types.JID, participantChanges []types.JID, action ParticipantChange) ([]types.GroupParticipant, error)
// ParticipantChangeAdd, ParticipantChangeRemove, ParticipantChangePromote, ParticipantChangeDemote
func (cli *Client) SetGroupName(ctx context.Context, jid types.JID, name string) error
func (cli *Client) SetGroupTopic(ctx context.Context, jid types.JID, previousID, newID, topic string) error
func (cli *Client) SetGroupAnnounce(ctx context.Context, jid types.JID, announce bool) error
func (cli *Client) SetGroupLocked(ctx context.Context, jid types.JID, locked bool) error
func (cli *Client) SetGroupPhoto(ctx context.Context, jid types.JID, avatar []byte) (string, error)   // types.EmptyJID = own profile picture
func (cli *Client) GetGroupInviteLink(ctx context.Context, jid types.JID, reset bool) (string, error)
func (cli *Client) LeaveGroup(ctx context.Context, jid types.JID) error
func (cli *Client) TryFetchPrivacySettings(ctx context.Context, ignoreCache bool) (*types.PrivacySettings, error)
func (cli *Client) SetPrivacySetting(ctx context.Context, name types.PrivacySettingType, value types.PrivacySetting) (types.PrivacySettings, error)
func (cli *Client) SetDefaultDisappearingTimer(ctx context.Context, timer time.Duration) error
func (cli *Client) SetStatusMessage(ctx context.Context, status types.SetStatusInput) error   // SetStatusInput{Text *string; Emoji *SetStatusEmoji; Duration jsontime.Seconds}
func (cli *Client) SendAppState(ctx context.Context, patch appstate.PatchInfo) error
func appstate.BuildSettingPushName(pushName string) appstate.PatchInfo   // profile name (§12.15); ErrNoPushName when the store has none
func (cli *Client) GetBlocklist(ctx context.Context, dhash string) (*types.Blocklist, error)
func (cli *Client) UpdateBlocklist(ctx context.Context, jid types.JID, action events.BlocklistChangeAction, dhash string) (*types.Blocklist, error)
func (cli *Client) RejectCall(ctx context.Context, callFrom types.JID, callID string) error
func (cli *Client) MarkRead(ctx context.Context, ids []types.MessageID, timestamp time.Time, chat, sender types.JID, receiptTypeExtra ...types.ReceiptType) error   // not used: TS never sent read receipts (§14.3)
```

**Event types the engine handles** (`go.mau.fi/whatsmeow/types/events`; behaviour in §12.6, §12.7, §12.9–§12.13): `Connected`, `Disconnected`, `KeepAliveTimeout`, `KeepAliveRestored`, `LoggedOut`, `TemporaryBan`, `ConnectFailure`, `ClientOutdated`, `StreamReplaced`, `StreamError`, `PairSuccess`, `PairPasskeyRequest`, `Message`, `UndecryptableMessage`, `Receipt`, `ChatPresence`, `Presence`, `OfflineSyncPreview`, `OfflineSyncCompleted`, `PushName`, `Contact`, `Picture`, `GroupInfo`, `JoinedGroup`, `Archive`, `Mute`, `Pin`, `MarkChatAsRead`, `DeleteChat`, `DeleteForMe`, `ClearChat`, `LabelEdit`, `LabelAssociationChat`, `Blocklist`, `MediaRetry`, `CallOffer`, `CallOfferNotice`, `CallAccept`, `CallReject`, `CallTerminate`. Every other type is ignored with a debug log that names the type.

When a signature here and the module disagree, the module wins: run `go doc go.mau.fi/whatsmeow.Client.<Method>` and fix this appendix in the same commit.
