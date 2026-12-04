# Decisions

Choices made where the plan, the TypeScript code and the captures did not already fix the behaviour. Dates are UTC.

## 2026-12-02 — startup boolean error text (§6.1)

§6.1 says a bad boolean is `Must be true or false`. Zod, and therefore zappaz-lite, emits `Invalid option: expected one of "true"|"false"`. The accepted values are still exactly `true` and `false`. The error text matches zod so an operator comparing the two servers sees the same sentence. The TypeScript tests only assert that the variable name appears.

## 2026-12-02 — retention day limit (§6.2)

The plan names 2,932,896 days as the safe maximum. The TypeScript refine is `Number.isFinite(new Date(Date.now() - days * 86_400_000).getTime())`, which allows on the order of 1e8 days and moves with the clock. Invalid shapes (`""`, `0`, `1.5`) produce zod's union message `Invalid input`. A number that matches `^[1-9]\d*$` but falls outside the JavaScript date range produces `Must be a positive integer of days within the supported date range or off`. Go uses that same pair of messages and the same date check via `clock.Now()`.

## 2026-12-02 — config errors are aggregated (§6.1)

`parseConfig` in TypeScript stops at the first schema (`EnvSchema`, then admin, then media), and a failing object skips the `APP_URL` transform. §6.1 says to collect every problem. `config.Load` reports database, app, admin and storage issues in one `Invalid environment configuration:` line, in that order.

## 2026-12-02 — dotenv `export` prefix (§6.1)

The parser accepts an optional `export ` prefix in addition to `KEY=VALUE`, `#` comments and quotes. There is still no interpolation. Real environment variables win, including empty ones.

## 2026-12-02 — map attributes in logs (§23.3)

Go maps have no insertion order. A map logged with `slog.Any` keeps at most 100 keys after sorting the names. Slices keep the first 100 in order, which is what the TypeScript sanitizer does.

## 2026-12-02 — sqlc install

Superseded the same day: gcc is installed. sqlc is still the official tarball, recorded under "host compiler and sqlc".

## 2026-12-02 — `make check` before the frontend exists (§25.2, M0)

`lint` and `test-web` skip the Bun steps when `web/package.json` is absent. M3 adds the frontend and those steps start running. `make check` still generates, lints Go and runs `go test -race`.

## 2026-12-02 — empty strings (§6.1)

`optionalString` in the TypeScript schema treats `""` as unset. That helper is used for the admin pair and the S3 string fields. `DATABASE_URL`, `CLIENT_SECRET`, `APP_URL`, `PORT`, `APP_ENV`, the booleans and `MEDIA_STORAGE_PATH` do not use it: an empty value is an error, not the default. `config.Load` does the same.

## 2026-12-02 — `go test -race` on this machine (§25.2)

Superseded the same day: gcc is installed and the race detector runs on the host. See "host compiler and sqlc".

## 2026-12-02 — error log messages (§29 item 10)

Go logs a sanitized `message` on error values. The ported sanitizer tests therefore assert specific secret strings, not that the substring `synthetic` is absent from a message that is not itself a credential pattern. Non-secret text in the error (`load device:`) stays.

## 2026-12-02 — host compiler and sqlc

`sudo dnf install go` also installed gcc. `go test -race` now runs on the host. The earlier note that the race detector needed the `golang:1.27.4` container is out of date. sqlc stays the official `sqlc_1.31.1_linux_amd64.tar.gz` in `~/go/bin`, the same version as §25.2. `golang.org/x/crypto` is a direct requirement because `argon2.IDKey` lives there. The version is still the §5 pin, v0.59.0.

## 2026-12-02 — body-read semaphore (§8.5)

The plan says a full body-read semaphore waits 15 seconds and then returns 429. The TypeScript limiter rejects immediately when four reads are active. The 15 second deadline is the read timeout (408), not the wait for a slot. Go matches TypeScript. Password hashing does wait, up to 10 seconds, as §9.1 says.

## 2026-12-02 — rate-limit clock (§8.9)

`time.Now` is forbidden outside `internal/clock`. The rate-limit message uses `clock.Now()`, so the zone text is UTC. §8.9 says the exact zone text is not contractual.

## 2026-12-02 — session removal before the engine exists (§9.4, §14.10)

Superseded by the M4 cleanup entry below. M2 deleted the `wa_sessions` row only.

## 2026-12-02 — M4 session cleanup and JID formatting (§12.14, §14.10)

`sessions.Service.Remove` unloads the socket, deletes the media prefix, then deletes the row. User deletion calls that method when the HTTP server was given the service. A missing session is skipped so a retry can finish. Auth tests that build `Auth` without the service still delete the row inside the user transaction.

`CreateJID` follows `JidCreator.createJid`, not the shorter wording in §12.14. Only `@g.us`, `@s.whatsapp.net`, `@lid` and `@broadcast` are returned unchanged. `formatBR` treats the first digit of the last eight as the joker and drops the unmatched digit before that group. `5531987654321` becomes `553187654321`. `5531912345678` stays.

Typing presence matches the sender JID exactly. Phone and LID identity matching waits for M5. Profile-picture refresh on connect waits for M10 because it needs the SSRF client. `SetMediaHTTPClient` waits for `internal/outbound` in M7. `connection.update` is logged until webhooks exist in M9. The log line has the session id, event, connection and reason. It does not include the QR text or a JID.

## 2026-12-02 — realtime ping and refresh tickers (§11)

The socket runs two tickers. Both default to 15 seconds. One sends pings. The other re-authenticates and re-checks subscriptions. A single ticker cannot make the ping timeout test fast without also revoking the session on every ping. Production intervals stay 15 seconds.

## 2026-12-02 — chat loader and engine are unset until later milestones (§10, §11)

`ChatLoader` and `Engine` are interfaces on the hub. M3 passes nil. A nil loader emits an empty chat snapshot. A nil engine reports the session disconnected and acks presence and sync with `{ok:false}`. The chat store arrives in M6 and the WhatsApp engine in M4. Callers pass them in then.

## 2026-12-02 — frontend test packages put back (§24.2)

`bun test` imports `sharp` from `web/test/frontend/pwa.test.ts` and `pg` from `web/test/chat/schema.test.ts`. Both files are in the §24.8 set. `sharp` 0.35.5 and `pg` ^8.23.0 are devDependencies again. `schema.test.ts` still skips unless `CHAT_TEST_DATABASE_URL` is set. The installed Bun is 1.4.2 and `packageManager` stays `bun@1.4.3`; `bun install` accepted the lock.

## 2026-12-02 — frontend tests run one at a time

`bun test` defaults to 20 concurrent tests. On Chrome 158, headless virtual time then drops clicks in `events-modal-browser` and `frontend-delete-browser`. Each file passes when run alone, and the same events-modal failure shows up in zappaz-lite under load. `make test-web` passes `--max-concurrency 1`. The assertions are unchanged.

## 2026-12-03 — message key type stays out of the JID helper (§13.6)

`jidutil` identifies contacts. `normalize` turns a message into the public DTO and calls `jidutil`. Giving `MessageContactIdentifiers` a small `MessageKey` (remote JID, alt, addressing mode) avoids an import cycle. The identifier rules are unchanged. A safe interactive URL is the original string when it parses as `http` or `https` with a host, which is what zod returned for the same inputs.

## 2026-12-03 — conversation list index direction (§7.2, §14.7)

The list order is `last_activity_at DESC NULLS LAST, id DESC`. A default btree is `ASC NULLS LAST`, and a backward scan of that is `DESC NULLS FIRST`, so Postgres will not use it for this order. `wa_conversations_list_idx` is `(session_id, is_group, last_activity_at DESC NULLS LAST, id DESC)`. The columns are the ones in §7.2.

## 2026-12-04 — manual phone for §26.6

The connected test phone reports WhatsApp for Android 2.26.47.82. Full history was imported on a new session with `sync_full_history` set before pairing. Two own messages are stored with `deleted_at` set. No row has `edited_at` set. The session webhook answered 200 for some events and 429 for most of the later ones.

## 2026-12-03 — send failure log omits the recipient (§15.1)

§15.1 logs `sessionId`, the recipient JID and the message type when `SendMessage` returns 500. A JID is personal data, so the error log keeps `sessionId`, `type` and `err` only. The message body stays out of the log as well. The history row still stores the recipient.
