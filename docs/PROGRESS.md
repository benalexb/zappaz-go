# Progress

Updated: 2026-12-02

## Milestone

M3 done. `make check` passed as one command (325 frontend pass, 8 skip, 0 fail). The dashboard shell still waits on `GET /api/v1/session` (M4).

## Done

- M0: module, config, logging, jsutil, clock, apperr, validate, `zappaz version` / `healthcheck`, architecture test, CI, Makefile.
- M1: `00001_init.sql` (goose up and down), pool, `InTx`, error mapping, advisory-lock keys, `zappaz migrate` (goose then whatsmeow), `testdb.New`, fixture builders.
- M2: HTTP platform (§8) and authentication (§9). `zappaz serve` listens, migrates, bootstraps the admin and shuts down on SIGTERM. `zappaz create-admin` inserts an administrator. No WhatsApp engine yet.

## Verified

- `make check` on the host: generate clean, `golangci-lint` 0 issues, `go test -race -count=1 ./...` against compose PostgreSQL 17, then `bun test --max-concurrency 1 ./test` (325 pass, 8 skip, 0 fail).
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

## M3 so far

- Event bus, realtime hub, budgets, chat/app/log publishers, and `GET /api/ws` are in the tree. `go test -race -count=1 ./...` passed, including `internal/realtime` (3.4s). `golangci-lint run` reported 0 issues.
- `web/` is the React app. `bun run build` wrote `internal/web/dist` and restored `.gitkeep`. `index.html` stays gitignored.
- `realtime-socket.test.ts` (9) and `auth-client.test.ts` passed. `bunx tsc -b` and `bunx biome ci src shared vite.config.ts` were clean before the last doc edits. Those edits do not touch TypeScript.
- Frontend suite: 323 pass, 8 skip (`schema.test.ts` without `CHAT_TEST_DATABASE_URL`). The three Chrome 158 hangs are fixed in the harness, not by skipping them.
  - `audio-auto-download.test.ts` and `voice-browser.test.ts` stub playback but still assigned a fake blob to `HTMLMediaElement.src`. Chrome 158 leaves that failed demux pending, so `--virtual-time-budget` never elapses and `--dump-dom` never returns. The page prelude in `web/test/chrome-media.ts` keeps the src visible to script and out of the demuxer. Both tests then pass in about 200ms, with the same 3 and 10 checks.
  - `contact-library-browser.test.ts` died with `Inspector.targetCrashed` while DevTools was attached, so the CDP evaluate never came back and the 90s timeout fired. Two triggers: opening the heavy fixture from `about:blank`, and a `<video>` whose bytes are an image. The test now opens the file directly, applies the viewport override after the first result (a 390px window is clamped to 500, and a 1440px first paint also crashed), and the video prelude reports a media error instead of starting the demuxer. Both viewports pass, 167 assertions.
- `events-modal-browser` selects the option inside the open dialog and retries the click until the chip is shown. A click on a detached list item left the edit payload as only `presence.update`. Eight solo runs then passed.
- `publishAppInvalidation` does not appear in the TypeScript auth, user, or API-key modules. The frontend invalidation enum is `sessions`, `webhooks`, `usage`, `logs`, `conversation-labels`, `quick-messages`. No `users` or `api-keys` resource was added. Another tab sees a password change because `change-password` deletes auth sessions and the 15s re-auth closes the socket with 4000. That path is covered by the Go test, not by an M3 screen.
- Installed Bun is 1.4.2. `packageManager` stays `bun@1.4.3`. `sharp` 0.35.5 and `pg` ^8.23.0 are devDependencies again because `pwa.test.ts` and `schema.test.ts` import them.
- `docker/Dockerfile` and `docker/docker-compose.prod.yml` are not in the tree. They belong to the packaging milestone. `docs/deployment.md` says so.
- Browser, throwaway database `zappaz_m3_check`: sign-in and `get-session` returned 200. The shell then requested `GET /api/v1/session`, got 404, and showed "Não foi possível verificar sua sessão." `AppRealtime` never mounted, so no WebSocket opened. Profile, password, API keys, users, and `app.invalidate` were not reachable. That route is M4 (§14.10, §19.2). The Vite document has no `Content-Security-Policy` header. The API responses do.

## Pending

- M4: WhatsApp engine lifecycle, QR, jid helpers, session REST (`GET /api/v1/session` first). Manual QR scan is the human stop.
- Manual dashboard pass. Blocked until `GET /api/v1/session` exists.
- `sessions.Remove` deletes the row only. Device logout arrives with the engine (M4). See `docs/DECISIONS.md`.

## Open questions

None. `events-modal-browser` is stable after the dialog-scoped retry (8/8 solo). Frontend tests still run one at a time because Chrome 158 segfaulted once inside the full suite (`chat-session-picker`, exit 139).

## Manual steps for a human

- Frontend tests run one at a time (`bun test --max-concurrency 1`) because Chrome 158 drops clicks when many headless tests share the machine.
- After M4's session list exists: log in, confirm one WebSocket per tab, edit the profile, change the password and watch the other tab lose the session (about 15s), create/list/revoke API keys, manage users. `app.invalidate` has no M3 screen that emits it.
- Pairing a test WhatsApp account starts at M4. Do not pair yet.
