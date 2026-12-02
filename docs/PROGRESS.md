# Progress

Updated: 2026-12-02

## Milestone

M2 done. Next is M3 (events, realtime, frontend).

## Done

- M0: module, config, logging, jsutil, clock, apperr, validate, `zappaz version` / `healthcheck`, architecture test, CI, Makefile.
- M1: `00001_init.sql` (goose up and down), pool, `InTx`, error mapping, advisory-lock keys, `zappaz migrate` (goose then whatsmeow), `testdb.New`, fixture builders.
- M2: HTTP platform (§8) and authentication (§9). `zappaz serve` listens, migrates, bootstraps the admin and shuts down on SIGTERM. `zappaz create-admin` inserts an administrator. No WhatsApp engine yet.

## Verified

- `make check` on the host: generate clean, `golangci-lint` 0 issues, `go test -race -count=1 ./...` against compose PostgreSQL 17. Frontend tests stay skipped until `web/package.json` (M3). `make build` still stops on `web-build` for the same reason.
- Host Go is the dnf package (`go1.27.4`) and gcc is installed, so the race detector builds here. sqlc v1.31.1, golangci-lint v2.15.0 and govulncheck v1.10.0 are in `~/go/bin`.
- API key rate limit: 200 parallel requests, `rateLimitMax=120`, exactly 120 successes.
- Manual, throwaway database `zappaz_m2_check` on port 3199:
  - `zappaz create-admin` printed `Administrator created` (exit 0). A second run printed the failure sentence and exited 1.
  - `GET /health` returned `{"ok":true}`.
  - `POST /api/auth/sign-in/email` returned the user and `Set-Cookie` (`Max-Age=86400`, `Path=/`, `HttpOnly`, `SameSite=Lax`, no `Secure` outside production).
  - `GET /api/auth/get-session` with that cookie returned the admin. The JSON has no session token.
  - `zappaz healthcheck` exited 0.
  - `SIGTERM` shut the process down in 3 ms, exit 0.

## TypeScript cases ported

- `server/src/lib/auth.ts`, `lib/auth-policy.ts`, `lib/api-key-scope.ts`, `middleware/auth.ts`, `middleware/role.ts`, `middleware/session.ts`, `modules/auth/route.ts`, `db/initialize-admin.ts`, `db/create-admin.ts`: routes, error bodies, cookie attributes, guard order, bootstrap and the CLI sentence.
- `server/src/middleware/cors.ts`, `security-headers.ts`, `private-response.ts`, `request-limits.ts`, `rate-limiter.ts`, `lib/client-ip.ts`: header and limit behaviour from §8 and the HTTP captures.
- `test/prisma/migrations.test.ts` and the last-admin 409 message, already covered in M1, stay in force for remove-user and set-role.

## Pending

- M3: event bus, native WebSocket, and the React app in `web/`. `make build` waits on that.
- `sessions.Remove` deletes the row only. Device logout arrives with the engine (M4). See `docs/DECISIONS.md`.

## Open questions

None that block M3.

## Manual steps for a human

None. Pairing a test WhatsApp account starts at M4. The M3 browser pass (login, profile, API keys, live invalidation) needs a look in the browser once the UI is wired.
