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

`sessions.Service.Remove` unloads the socket, deletes the media prefix, then deletes the row. User deletion calls that method when the HTTP server was given the service. A missing session is skipped so a retry can finish. Auth tests that build `Auth` without the service delete only the row.

`CreateJID` follows `JidCreator.createJid`, not the shorter wording in §12.14. Only `@g.us`, `@s.whatsapp.net`, `@lid` and `@broadcast` are returned unchanged. `formatBR` treats the first digit of the last eight as the joker and drops the unmatched digit before that group. `5531987654321` becomes `553187654321`. `5531912345678` stays.

Typing presence matches the sender JID exactly. Phone and LID identity matching waits for M5. Profile-picture refresh on connect waits for M10 because it needs the SSRF client. `SetMediaHTTPClient` waits for `internal/outbound` in M7. `connection.update` is logged until webhooks exist in M9. The log line has the session id, event, connection and reason. It does not include the QR text or a JID.

## 2026-12-02 — realtime ping and refresh tickers (§11)

The socket runs two tickers. Both default to 15 seconds. One sends pings. The other re-authenticates and re-checks subscriptions. A single ticker cannot make the ping timeout test fast without also revoking the session on every ping. Production intervals stay 15 seconds.

## 2026-12-02 — chat loader and engine are unset until later milestones (§10, §11)

`ChatLoader` and `Engine` are interfaces on the hub. M3 passes nil. A nil loader emits an empty chat snapshot. A nil engine reports the session disconnected and acks presence and sync with `{ok:false}`. The chat store arrives in M6 and the WhatsApp engine in M4. Callers pass them in then. (M4 connected the engine. The loader was forgotten until issue #69; see "The chat store feeds the realtime hub" below.)

## 2026-12-02 — frontend test packages put back (§24.2)

`bun test` imports `sharp` from `web/test/frontend/pwa.test.ts`, which is in the §24.8 set. `sharp` 0.35.5 is a devDependency again. The installed Bun is 1.4.2 and `packageManager` stays `bun@1.4.3`; `bun install` accepted the lock.

## 2026-12-02 — frontend tests run one at a time

`bun test` defaults to 20 concurrent tests. On Chrome 158, headless virtual time then drops clicks in `events-modal-browser` and `frontend-delete-browser`. Each file passes when run alone, and the same events-modal failure shows up in zappaz-lite under load. `make test-web` passes `--max-concurrency 1`. The assertions are unchanged.

## 2026-12-03 — message key type stays out of the JID helper (§13.6)

`jidutil` identifies contacts. `normalize` turns a message into the public DTO and calls `jidutil`. Giving `MessageContactIdentifiers` a small `MessageKey` (remote JID, alt, addressing mode) avoids an import cycle. The identifier rules are unchanged. A safe interactive URL is the original string when it parses as `http` or `https` with a host, which is what zod returned for the same inputs.

## 2026-12-03 — conversation list index direction (§7.2, §14.7)

The list order is `last_activity_at DESC NULLS LAST, id DESC`. A default btree is `ASC NULLS LAST`, and a backward scan of that is `DESC NULLS FIRST`, so Postgres will not use it for this order. `wa_conversations_list_idx` is `(session_id, is_group, last_activity_at DESC NULLS LAST, id DESC)`. The columns are the ones in §7.2.

## 2026-12-04 — manual run of §26.6

The owner ran §26.6 with a test phone on WhatsApp for Android 2.26.47.82 and accepted it as covering the milestone. What was exercised:

- Steps 1 and 2: sign-in as the bootstrap admin, pairing by QR, and reconnect after a server restart without a QR. The reconnect needed `595d780`: a saved `open` status used to leave the runtime with no socket. The `dialing` flag now stops a second dial while the first one runs.
- Full history import on a new session with `sync_full_history` set before pairing: 112,690 messages in 703 conversations.
- Step 3: each message type sent and received. Two own messages are stored with `deleted_at` set. The session webhook logged a row per delivery. The 429 responses came from webhook.site, which rate-limits free URLs, so the rows with that status are correct (§17.4). The owner considers webhook delivery proven, so the local-receiver re-run is dropped.
- Steps 5 and 6: group actions, privacy settings and MCP. Signed-in `/docs` rendered and its Test request returned 200. The retention job pruned a clone of the database (§22).

Still open:

- Step 7, logout and delete. They were skipped so the main session's history would survive. Run them on a separate session paired to the same test phone as an extra linked device: log out from the phone (`LoggedOut`, status `close`, messages cleared, the `whatsmeow_device` row gone), pair again and log out from the app, then delete the session from the UI (row and media prefix gone). `TestWhatsApp` covers the app logout and the device row.
- A live edit. No row has `edited_at` set. Edit a message on the phone and one from the chat UI: each should set `edited_at`, change the stored text and forward one `messages.update`. `TestUpdateEditRevokeReceiptPollAndLiveLocation` covers the store.
- Step 8, `TestWhatsApp` (`go test -tags whatsapp`), has not been run against a phone yet. It sends a poll and waits for a decrypted vote, which is the live check for [#2](https://github.com/benalexb/zappaz-go/issues/2).
- Reconnect after a 440 ([#3](https://github.com/benalexb/zappaz-go/issues/3)). `837c0b8` fixed it and `TestConnectAfterTerminalClose` covers it with fakes. The live check is in `docs/PROGRESS.md`.

## 2026-12-03 — send failure log omits the recipient (§15.1)

§15.1 logs `sessionId`, the recipient JID and the message type when `SendMessage` returns 500. A JID is personal data, so the error log keeps `sessionId`, `type` and `err` only. The message body stays out of the log as well. The history row still stores the recipient.

## 2026-12-05 — frontend tests in CI (§25.5)

The `web` job had failed on every push since M11, so the `docker` job never ran. Three causes, fixed together:

- Fixtures wrote under `/tmp/opencode`, which only the Makefile created. `web/test/support/tmp.ts` now puts them under `os.tmpdir()` with a `zappaz-` prefix; set `TMPDIR` to move them. Runtimes that a test spawns use `tmpdir()` as `cwd` and `HOME`, so they still load no `web/.env`, bunfig or tsconfig. `conversation-actions` used `web/` as `HOME`, which is how Bun's transpiler cache ended up committed under `web/.bun`. That directory is now ignored and untracked.
- CI ran `bun test` at its default concurrency. CI now calls `make test-web`, so it runs one test at a time like every other run (see 2026-12-02).
- Chrome came from the runner image. CI installs Chrome for Testing 158.0.8127.88 with `browser-actions/setup-chrome` and passes `CHROME_PATH`. `web/test/support/chrome.ts` reads that, then `google-chrome`, then the macOS app. With `CI=true` it throws when none exists, as `testdb` does for PostgreSQL. Bun comes from `packageManager`, now 1.4.5 like the Dockerfile.

Running the suite one test at a time still failed now and then. Each fix removes a race and leaves the assertions as they were:

- `contact-library-browser`: Chrome 158 killed the renderer (SIGTRAP) in about half the runs, right after the gallery tore down its audio player, which had loaded a WAV blob. The page now also loads `isolatedMediaSrcScript`, as the voice tests do, so audio sources stay in script. Videos still report a failed load. The test passed 15 of 15 runs afterwards.
- Twelve browser tests read `DevToolsActivePort` in a loop that slept only when the file was missing. Chrome creates the file before it writes the port, so an empty read spun through all 100 tries in a few milliseconds and failed with "Chrome debugging port unavailable". `devToolsPort()` in `support/chrome.ts` waits on an empty file as well.
- `history-scroll` and `video-player-browser` could evaluate before the file document committed, because `/json/list` shows its URL early, and failed with "Execution context was destroyed". They resend the evaluate, up to five times, when that happens.
- `attachment-browser`: `focus()` scrolled the editor rail when the item was clipped, and the editor hides tooltips on any scroll, so the focus-tooltip check raced. The check focuses with `preventScroll`. The editor decodes its image off the main thread while virtual time runs ahead. Under CPU load that took more than the 100 polls `waitFor` allowed, so it now allows 400, and the virtual-time budget is 60 s. Normal runs need 1 to 20 polls.

With `web` green, the `docker` job ran for the first time and its smoke test failed: it started the app 0.2 s after the Postgres container, and `serve` exits when its one startup ping fails. The step now waits for Postgres to accept TCP connections first. A plain `pg_isready` over the socket passes during initdb, before the server restarts and listens on TCP. The app logs are printed when the job fails.

The third CI run then failed in Go: `TestCursorRejects` changed the last character of the cursor MAC. That character of a 43-character unpadded base64url string carries 2 padding bits, so swapping `A` for `B` decoded to the same MAC in 1 run of 16. The test now changes the first character. `-count=300` failed before the change and `-count=2000` passes after. `DecodeCursor` still accepts non-zero padding bits, as before.

## 2026-12-05 — precompressed web build (§1.3, §8.10)

The binary embeds the Vite build gzipped, which takes it from 44.6 MB to 38.4 MB without dropping pclntab or the PDF viewer. Choices the plan did not fix:

- A file stays plain unless gzip saves at least 5%. Images, `woff2` and other packed formats stay plain and carry no `Vary`.
- A `.gz` suffix in `internal/web/dist` always means "stored gzipped". The index refuses a name stored both plain and gzipped, and `precompress` refuses to overwrite an existing `.gz`.
- ETags hash the stored bytes, so they are computed without decoding. The gzip variant adds `-gz` inside the quotes, and the two never match each other.
- A client without gzip gets the file decoded in memory, which keeps `Range`, `If-None-Match` and `HEAD` on `http.ServeContent`. Browsers always send gzip, so this path is for tools such as `curl`.
- The index is built on the first request, not at init: `zappaz healthcheck` runs every 15 s and links the same package.
- `Content-Type` is computed once, as `ServeContent` would: by extension, else sniffed from the first 512 decoded bytes. Sniffing the stored bytes would return `application/x-gzip`.

## 2026-12-05 — load target is per process, not per session (§27 M12)

`TestInboundHandle` drives one session. Ingest for one session is serial by design: whatsmeow delivers one event at a time per client, and `chat.Store` takes the session advisory lock for each message. Each message is ten round trips (begin, lock, seven statements, commit). `pg_stat_statements` put the server time well under 1 ms of that, so one session tops out at roughly 1 / (round trips + commit): 859.37/s on the owner's machine and 459 to 733/s in a 4-core cloud container. That is enough for one WhatsApp account.

The 1,000/s target is for the process. `TestInboundHandleSessions` opens four sessions on one engine, each with its own row and fake client, and drives each at 262/s from its own goroutine for 60 s. Each is offered 5% more than its share because a paced loop that keeps up ends a hair past the window and would report 999.9/s. It asserts at least 1,000/s in total, flat goroutines and heap, and matching row and forward counts. In the cloud container it reached 1,047.99/s (62,881 calls), p99 3.62 ms, goroutines 3 to 3, heap 2,862,520 to 2,870,720 bytes. Five of six 60 s runs passed. The one that failed, at 860.62/s, was the first run on a newly initialised cluster. A CPU profile of a passing run showed the Go process at about 73% of one core and the four Postgres backends under 20% each, so the time is round-trip latency, not CPU. Batching the per-message statements with `pgx.Batch` is the lever if a single session ever needs more. It is not needed for the target.

## 2026-12-25 — UI translation library and language choice (§5, §29.7)

`AGENTS.md` asks for a reason before a new dependency. The interface needs plurals, placeholders, markup inside sentences and a re-render when the language changes, and nothing in §5 does that. `i18next` with `react-i18next` (both MIT) won over Lingui because its calls are plain functions: many browser tests build their fixtures with `Bun.build`, which does not run the Vite Babel plugins that Lingui's macros need. Neither library uses `eval`, which the CSP forbids. The whole change adds about 44 KB gzipped to the build, catalogs and country names included.

- **Order:** the saved choice, then `navigator.languages`, then English. The choice is in `localStorage`, like the theme. A setting per account would need a column in `users` and an API change.
- **One chunk per locale**, loaded before the first render. There is no fallback language, because a second catalog would have to be downloaded. A test keeps the keys equal instead.
- **Zod's messages for the three languages are in the main bundle.** They are small, and `Bun.build` runs Zod in the wrong order when one of its files is also behind an `import()`.
- **`Form` validates again on a language change.** React Hook Form stores the message as text, so the fields that show an error would keep the old language. This covers top-level fields. An error from `setError` without a `type` stays as it is, because only the caller knows how to build it again.
- **English text that `pt-BR` users already saw is now Portuguese** on the converted screens: country names, "Select a country", and the labels that screen readers announce for notifications, the mobile sidebar and spinners. The message for a name or password that is too long was Zod's English one and now has its own text. The rest of the wording did not change.
- **Spanish formats use `es-419`**, so 1,234.5 as in Latin America, not 1234,5 as in Spain.
- **A language that cannot load at startup** leaves one English message on the page, since no catalog arrived (the same message as [any failed start](#2026-12-30--a-script-that-does-not-load-no-section)). After the first visit the service worker has the three chunks.
- **Hard-coded `pt-BR` formats stayed** in the 14 files that had them until their screens were converted (#29, #30). An English date such as 12/5 inside a Portuguese page would be read as 12 May.

## 2026-12-25 — Text for messages that WhatsApp sends without one (§13.4, §13.5, §13.7, §29.7)

- **Button labels are `null`, not a placeholder.** Issue #32 proposed that the UI ignore the label of every `unsupported` button. A button with a label from the sender, such as "Copy code", is also `unsupported`, so that would hide real text. The same applies to the `Abrir link` and `Ligar` defaults, which the issue did not list. A call button without a label now reads "Unsupported action", because nothing else in the contract says it is a call.
- **Migration `00003` looks in the original message.** "Ver opções" or "Ligar" can be a real label, and the saved value alone does not tell. A value is cleared only when its text is not in `raw_content`. A message that has the same words in another field keeps them. So does the quote in an edited message, because the edit replaces the original.
- **The placeholders in older rows stay in Portuguese** for albums, notices and unavailable messages. The UI ignores them, and the API documents `type`, `system` and `unavailable` as the way to tell these messages apart.
- **A quote of an unavailable message that is not loaded** reads "Message unavailable", without the reason, because the quote in the API has only the type and the text.

## 2026-12-25 — sessions, webhooks, keys, users, logs and usage in three languages (§29.7)

- **The test message is written in the sender's language**, captions, contact name and file name included. The person who receives it has no language in Zappaz, and the one who presses the button is the one who has to recognise it.
- **More English text that `pt-BR` users saw is now Portuguese:** the toasts after sending each type of message, "Response" and "Event:" in the log details, the item counts in the JSON viewer, the image text in the create session dialog, the country names in the test message field (and so their order), "Remove" and "Clear all" in the event picker, and Zod's own message for a value that is too long.
- **The event picker still has a hidden "Dismiss" button for screen readers.** `@base-ui/react` hard-codes that label.
- **Webhook event names are never translated.** `eventLabel()` makes the readable form from the identifier in every language, so what a person selects matches what the payload carries. Header names and JSON are shown as they are.
- **Totals in the paginated tables and the usage chart are formatted**, so 1234 now shows as 1.234 in Portuguese.

## 2026-12-25 — Chat translation (§5)

- **`pt-BR` wording that changed.** Counts of one now use the singular ("1 conversa", "1 mídia", "1 arquivo") where the old text wrote the plural or "(s)". Counts have thousands separators, and sizes have a decimal comma ("1,5 MiB"). Labels that were in English for every user are now translated: the seek and volume sliders, the carousel, the close button of a dialog footer, and the filter and sticker names of the image editor. The voice recorder had two versions of the sentence for an audio processor that does not close, and now has the longer one.
- **An edited image is saved as `photo-edited.png` in every language**, instead of `-editada`. The recipient sees the file name, and their language is unknown.
- **The contact list sorts and filters in the component**, not in `chatSavedContactsAtom`. Both follow the rules of the language, and an atom would not run again when the language changes.
- **Emoji search loads the data of the active language** in its own chunk, so Spanish and English users search in their own words. The service worker precaches the three languages (about 50 kB each, compressed), as it does every chunk: after a deploy, a page that is still open can only load the old chunks from that cache.
- **The image editor's labels are TypeScript files next to the catalogs** (`locales/<locale>/image-editor.ts`). The package brings the English ones and reads single braces (`{name}`), so they do not go through i18next. They load with the editor, not with the page.

## 2026-12-25 — MCP `delete_message` without confirmation (§15.6, §20.3)

- **An error result with the reason, not a success with a `deleted: null` field.** An MCP client reads `isError` before the text, and `edit_message` already reports the same situations as errors.
- **No new error code.** A tool error carries only its message, so a code would reach nobody through MCP. The failed revoke uses the same 502 and message as the chat route.
- **The store returns the reason in `APIDeleteResult.Err`**, not as a second return value, because the HTTP route must keep answering 200 with `deleted: null` (§15.6), as zappaz-lite does.
- **The message does not say "do not retry automatically"**, unlike an edit. The request names the message to remove, so repeating it cannot remove anything else.

## 2026-12-25 — a failed user removal leaves the account blocked (§9.4, §14.10)

The block used to share one transaction with the whole removal, so a failure undid it. It now has its own transaction, as §9.4 asks.

- **Creating a session checks the block again.** A request that was authenticated just before the block could add a session after the removal had listed them, and the user row could then not be deleted. Both sides take `session-quota:<userId>`. A login or an API key created in the same window needs nothing: every use checks the block, and deleting the user deletes both.
- **The first failure stops the removal.** The sessions after it stay as they are, and their webhooks keep working, until a call gets past the one that fails. An administrator can remove them one by one in the meantime.
- **There is no way to unblock a user.** Repeating the removal is the only way forward. `ADMIN_RESET_PASSWORD` changes the password of a blocked administrator but does not let them in. The API lists the user with `banned: true`; the users page does not show it.

## 2026-12-25 — Archiving clears a disconnected session (§12.7, §14.10, §29.7)

- **A device that WhatsApp did not unlink does not fail the archive.** Only a connected client can unlink itself. Connecting a closed session just to unlink it could take the connection from another client, or wait for a network that is down. The login is deleted in every case, so a retry could not unlink the device either. It is logged, and the API documents that the device has to be removed on the phone.
- **A failed archive leaves the session logged out, and enabled if it was enabled.** The messages and media that could not be deleted are still there. The administrator can repeat the archive, or connect the session again.
- **A logout still only logs a login that it could not delete.** The row no longer names that device, so a restart cannot log the session in again. The next archive or logout in the same process tries again, and so does the next startup. An archive returns the error and keeps `device_jid`.
- **The archive marks the row itself, through a function that the service passes in.** It does so before the runtime goes and with its own time limit. If the request ended during a long cleanup, the session would otherwise come back empty, and a connect in that gap would dial a client that nobody owns.
- **Logout and disable changed in two ways**, because they share the cleanup. They delete the stored login of a session that has no client, which used to wait for the next startup. When both the unlink and the media cleanup fail, the answer is the 503 of the cleanup, not a 500.
- **Sessions archived before this change keep their data** until they are archived again or deleted. No migration deletes it.

## 2026-12-25 — chat constraint tests moved to Go (§24.8)

`web/test/chat/schema.test.ts` came from zappaz-lite and used its Prisma table names, so it could not pass against this schema. It skipped unless `CHAT_TEST_DATABASE_URL` was set, and nothing set it. The §24.8 import check selected it because it reached the database through `pg` and not through server code. It is deleted together with the `pg` devDependency. `TestChatConstraints` in `internal/db` checks the same rules on the current tables, and `TestPruneMessages` in `internal/chat` covers the media row deleted with its message.

## 2026-12-25 — Stored group messages (§14.7, §19.5, §20.3)

- **The reference is now the fork `benalexb/zappaz-lite@3eaffca`.** It has the group message route and tool, which the original does not.
- **Route parameters are decoded for every API route, not only the new one.** chi hands them out escaped when a client escapes more than Go would, and `encodeURIComponent` escapes the `@` of a JID. The new route would have refused every such client. The routes that already took a JID got the escaped text too.
- **A cursor sent with an empty `before` or `after` counts as not sent**, as in the other message lists. With an empty `before`, zappaz-lite ignores the `after` cursor and returns the oldest messages.

## 2026-12-25 — more than 100 sessions for one user (§6.2, §14.10, §19.2, §29.7)

`SESSION_QUOTA_PER_USER` lets one user pass the 100 sessions of a page. zappaz-lite kept two problems that this exposes.

- **The web app reads every page of the session list.** It asked for the first page only, so the sessions after the 100th were missing from the sessions page and the pickers.
- **The list is ordered by name and then by `id`.** The name can repeat, and without a second key PostgreSQL can put a session on two pages and leave another one out.

## 2026-12-25 — the flaky `contact-library-browser` test (§25.5, §29.7)

It had two causes, and only the first was in the app.

- **The app read the wrong visibility report.** Chrome can deliver "hidden" and "visible" in one `IntersectionObserver` call, oldest first, and the media library and the PDF viewer read the first. Both now use `isIntersectingNow()`. `MergedReportsObserver` in `web/test/support/` forces that order, so the checks do not depend on timing.
- **The test could attach to Chrome's blank first page.** `/json/list` shows that page until the fixture replaces it, and a script sent there dies with it. Under CPU load this happened in 13 of 21 starts. The test now waits until the list shows the fixture's title. `history-scroll` and `video-player-browser` have the same race and resend the script instead.

## 2026-12-25 — Sessions connect after the server listens (§12.16, §22.3, §29.7)

- **A session that waits for its turn is `connecting`, not `close`.** In this app `close` means that someone has to press Connect, and this session connects by itself. One `UPDATE` stores the status before the server listens, because the rows still say `open` from before the restart. If it fails, the startup stops.
- **A connect request does not wait for the turn and is not counted in the four.** The person may be waiting for a QR code, and other connect requests have no limit either.
- **A logout, disable, archive or delete before the turn does not connect only to unlink the device.** This is the rule for every session without a connection (see "Archiving clears a disconnected session"). The login is deleted here, and the device stays under Linked devices on the phone until it is removed there.
- **The webhooks load before the server listens, one query for each session.** Every other runtime loads them before its first dial, whichever call added it: the connect that adds a runtime is not always the one that dials.
- **A connection has 20 seconds until its websocket is open, proxy included.** whatsmeow has no limit there, so four silent connections would have stopped the queue. A limit on the response alone does not cover a SOCKS proxy that never answers. The next step, the noise handshake, already has 20 seconds. The limit applies to every connect, not only at startup.
- **A canceled logout, disable or delete can still wait for the socket.** whatsmeow holds one lock while it connects, and `Logout` needs it. Not waiting would mean canceling the connect, and then the device could not be unlinked.
- **A shutdown and a logout end whatsmeow's context before they disconnect.** `Disconnect` alone does not stop a reconnect that is about to start. A message that was stored but not yet acknowledged comes again after the restart, and its webhook can then be sent twice. That was already possible, because the disconnect came while handlers ran.
- **A delete disables the row before it unloads the session.** The other order left a session that was still enabled when the request ended early, and a connect in between could open a client that nobody owned. When a later step fails, the session stays disabled, and repeating the delete finishes it.
- **The warning about a device that was not unlinked says that it may stay on the phone.** An earlier attempt can have unlinked it and then failed to delete the login.

## 2026-12-26 — A delete waits for a running logout (§12.7, §29.7)

- **It waits even when its request has ended, like a disable.** Giving up would leave a runtime that still counts as enabled, with its webhooks loaded. A connection attempt, the request that unlinks the device and the cleanup of the data have time limits, so in the worst case it takes some minutes. The short writes to the session row and the login have none: while the database hangs, the delete hangs too.
- **A temporary ban deletes the login only when it closed the client itself.** When a logout or a delete is already running, that one deletes the login.
- **A login that a disable could not delete stays until the next startup**, unless a delete was waiting for that disable and could delete it. No row names it and its runtime is gone. The startup deletes it as an orphan.

## 2026-12-26 — The running session follows the stored one (§14.10, §29.7)

- **The transaction still ends with the request, and what follows does not.** An update that is cut off before the commit is simply not stored. Once it is stored, only the wait for a QR code ends with the request. A disable now unlinks the device on the phone even then, where it used to delete the login only. It has 5 s for that: whatsmeow can wait 75 s for an answer, and a shutdown would then give up on the requests and skip its other steps.
- **When the server stops, that logout and each database step that outlives a request have 5 s left.** That stays below the 20 s of the shutdown. The next start loads the sessions as they are stored. One that was disabled, and whose row could not be read by then, keeps its login, its messages and the device on the phone; archiving or deleting it clears them.
- **After a failed commit the row is read again behind a row lock.** The connection can break while PostgreSQL is still committing. A plain read would then see the old row, and the change would land right after it.
- **That read is repeated for up to 30 s.** A restart of the database at the moment of the commit also breaks the first reads after it, and a session that is stored as disabled would keep running. The same goes for the read after a load: a session that runs must not be answered with an error, or a create would be repeated. A connect reads only once, because otherwise each one would answer late during an outage.
- **The caller of an update still gets the error of the commit**, even when the change turns out to be stored. Repeating an update is harmless. Repeating a create is not, so it returns the session when it is stored and started.
- **The lock for updates is in memory and does not cover a dial.** A dial can take 40 seconds. Whoever loads a session reads the row again afterwards instead. Archive, delete and connect do their work without the lock: they can run for minutes, and the engine already orders them. They take it at their end, to match the runtime with the row. A delete does that only when it failed.
- **Two changes of different settings are both kept.** The update writes all settings, so two at the same time used to undo each other. zappaz-lite writes only the ones that were sent.

## 2026-12-26 — The chat store feeds the realtime hub (§11.8, §29.7)

The hub never got its `ChatLoader`, so an open chat showed no new message, tick, edit or media until a reload ([#69](https://github.com/benalexb/zappaz-go/issues/69)). The hub's tests used a fake loader and passed.

- **`httpapi.New` sets the loader from the store given to `WithChat`.** It is not a separate option, because a server with chat routes and no loader is always a mistake, and nothing reported it.
- **A load that fails counts as a failed access check.** The change is already committed and no later event repeats it, so only an HTTP refetch can show it. `app.resync` follows the next periodic check that works, as in [#66](https://github.com/benalexb/zappaz-go/issues/66).
- **Chat changes wait in one queue per session and take no work slot.** With the slots of zappaz-lite, one change used a slot per tab for as long as the load took: from three tabs on, a few messages at once lost events, and the resync that followed was refused as well. The queue also keeps the events of a session in order. Four snapshots load at once, so a history import cannot take the whole database pool. A load takes its turn for one change only: with a turn for the whole queue, imports in other sessions delayed a new message by seconds.
- **A queue with 256 changes, or whose oldest one waited 5 seconds, is replaced by `app.resync` and its newest change.** The reload is then the faster way to show them. On a reload the web app subscribes again and gets the current session state, and an older state sent after it would stay on the screen.
- **The load belongs to the hub, not to a socket, and has 5 seconds.** All tabs share the result, so closing one must not cancel it. Each query of an access check has 5 seconds too, and the tabs are checked at the same time. Later events of the session wait for both.
- **The web app keeps live messages until a resync has loaded the pages.** They are its only copy until then. After a temporary failure it asks again every 10 seconds, but only for what is on the screen and did not load. A reload that another request cuts off runs again.
- **Imported messages refetch the pages of the open conversation.** Adding thousands of them one by one froze the tab.
- **The last message is the one in the database, also after the retention job.** The plan described zappaz-lite as leaving it out whenever messages were pruned, which hides a conversation that still has messages. An empty conversation is sent only after messages were removed, as `docs/chat/conversations.md` says.

## 2026-12-26 — The server downloads the history batches itself (§12.10, §29.7)

whatsmeow confirms a history batch before it downloads it and keeps the ones it still has to download in memory, for one client. A connect that opened a new client lost them ([#76](https://github.com/benalexb/zappaz-go/issues/76)).

- **The notification goes to PostgreSQL as soon as it arrives.** whatsmeow has already sent a receipt for it then, so WhatsApp may not send it again. That is why neither a stop nor a short outage of the database cuts the write off. A queue in memory that belongs to the login would survive a new client, but not a restart, and WhatsApp does not send a confirmed batch again. It is one small table, and the import could be repeated already.
- **A finished batch keeps its row, without the notification.** WhatsApp repeats a message whose acknowledgement got lost, and the file is already deleted from its server by then. Without the row, a complete import would end as failed. There are few rows, and they go with the login.
- **The batches wait for one that is tried again.** The order and "complete" stay simple. The price is a delay of up to about 10 minutes.
- **Attempts are counted in the row before they start.** A batch that makes the process run out of memory would otherwise do it after every restart. A few restarts during one large batch use up attempts too, but 8 is far from that in practice. Waiting for a connection does not count.
- **An unavailable database is a reason to try again, not a failed import.** Before, a short restart of PostgreSQL lost the batch.
- **whatsmeow stores its part of a batch before the import goes on, not in the background.** A logout can then wait for it. In the background it could store data of a login that was just deleted. The import starts a little later.
- **With full sync turned off the batches are still downloaded.** whatsmeow did that before too, and it needs the LID mappings and push names in them.

## 2026-12-26 — Text that PostgreSQL refuses (§12.9, §12.10, §14.2, §29.7)

One NUL character in a message or a name lost a live message or the rest of a history batch ([#78](https://github.com/benalexb/zappaz-go/issues/78)).

- **U+FFFD replaces the character; it is not removed.** The JSON encoder already does this with bytes that are not UTF-8, and so do the route parameters. Removing a character could also join two harmless parts into a link.
- **The result of the normalizer is cleaned, not the protobuf and not the SQL arguments.** The protobuf is shared with the webhooks and holds the original for downloads and quotes, and a cleaned poll option would no longer match its votes. Cleaning every SQL argument would also change identifiers without a sign.
- **Webhooks still get the text as WhatsApp sent it.** Only their log is cleaned. It had to be, because a delivery without a log cannot be sent again.
- **A message ID, chat or sender with such a character is refused.** WhatsApp gives out none, so only a modified client can send a message with such an ID. It loses its own message.
- **A batch with refused items counts as imported.** It is not tried again and its file is deleted from the media server, as after an identity conflict, because another attempt would end the same way.
- **One log line for each batch.** The same reason can refuse thousands of items.

## 2026-12-26 — Text that PostgreSQL refuses in whatsmeow's tables (§12.4, §12.10)

One bad message ID in a history batch lost the secrets of all its messages, and with them later poll votes and edits ([#80](https://github.com/benalexb/zappaz-go/issues/80)).

- **The stores are wrapped, not the SQL connection.** Only there is it known what is a name and what is an identifier. A wrapper around the driver would have to clean both or none.
- **The wrappers embed whatsmeow's own types, not its interfaces.** A method that an update adds is then still found. The LID mappings are the exception, and there the build fails when the interface grows.
- **A call for a single bad identifier is passed on and fails.** It loses only itself, and whatsmeow logs it. An answer such as "not found" would hide it.
- **A failed write of LID mappings drops the cache of all of them.** whatsmeow has no way to take one out. A new cache costs one short query for each contact that is looked up again, and one short write for each mapping that arrives again.
- **A write that fails for a passing reason makes the import try the batch again.** The secrets are only in that batch, and WhatsApp does not send it twice. The price is another download of the batch. If it never works, the last attempt imports the batch all the same: its messages are worth more than the secrets.
- **A companion nonce with such a character is dropped.** It is an identifier, and PostgreSQL would refuse every later change of the device row. Without it, whatsmeow deletes an imported batch without the header that carries it.

## 2026-12-26 — Mentions in every kind of message (§15.2, §15.3, §15.7, §29.4)

The API took `mentions` for media, contacts and locations and dropped them ([#83](https://github.com/benalexb/zappaz-go/issues/83)).

- **Audio and contacts carry them too, although they have no text to highlight.** WhatsApp has the field in every one of these messages, and Baileys filled it for all of them. Refusing it there would break clients that send the same fields to every route.
- **The text is not compared with the list and not changed.** Text messages never did that either. A client may want to mention someone without an `@number`.
- **A mention that names neither a person nor a bot is refused, also for text.** `abc` became the JID `@s.whatsapp.net`, two numbers in one entry became a group, and the send still succeeded without mentioning anyone. On the other routes this did no harm until now, because the mentions were dropped.

## 2026-12-26 — A failed move of encryption sessions to the LID (§12.4)

A move that failed was not repeated on the same client, and the one of the next connect replaced newer sessions with old ones ([#82](https://github.com/benalexb/zappaz-go/issues/82)). A cancelled request was enough to make it fail.

- **Both sessions are kept, because nothing says which one is newer.** Usually it is the one under the LID. But when we know a contact only from a group that hides phone numbers, and then write to another group of hers that shows them, the newer one is under the phone number, without any failure. Keeping only one of them loses messages in one of the two cases. libsignal keeps previous states for the same purpose and tries them all.
- **The session of the LID stays the one in use, also when the contact has not answered it.** She can always read a message of such a session, because it brings what a new session needs. The one of the phone number can be one that she has lost.
- **The previous states of a session stay as they are stored.** libsignal's Go version tries the states one by one and changes a state even when the message does not fit it. The contact uses both sessions while messages cross, so no order avoids that, and a changed state is worse than a lost one: she can still read nothing that we send with it. We put the states back when whatsmeow stores the session, which costs one short query, and only for a session with previous states. A copy of libsignal with a fix would be more to maintain.
- **A session goes with its identity key.** A contact with another identity key has installed WhatsApp again, and the old session is useless. With the key of one address and the session of the other, whatsmeow would leave the device out of our messages. The newer key can only be under the phone number when she installs WhatsApp again before we learn her LID and after we stored something under it. WhatsApp's retry then makes a new session, as after any lost session.
- **The move is not blocked after a failure.** The other choice was to refuse the LID until the move worked. That would also stop messages that need no old session, and it does not help after a restart.
- **It is repeated once in the call, without a pause.** This helps when a connection was cut. In a longer outage every message fails at the same place as before: whatsmeow looks up the message in the database first, and does not confirm it when that fails, so WhatsApp sends it again after the next connect.
- **whatsmeow's own function still does the move.** It runs in a store that is used once, so that its memory of moved contacts does not count. Our SQL only finds the rows, and a test fails when whatsmeow gets another table.
- **One query first finds out if there is anything to move.** Mostly there is nothing, and whatsmeow's six queries each read all rows of the device. With 20,000 sessions and 50,000 sender keys, a first message to a group is about as fast as before, instead of 60% slower.

## 2026-12-26 — Old sessions of a contact who installs WhatsApp again (§12.4)

whatsmeow kept the sessions under the LID, so our next message to the contact could not be read until WhatsApp asked for it again ([#90](https://github.com/benalexb/zappaz-go/issues/90)).

- **The event is handled, not `DeleteAllSessions`.** whatsmeow gives that method only the user, without the server and the device. A change of a linked device would then also delete the good session with the phone.
- **A session with an identity key that is newer than the change is kept.** The notice can be handled after the first message of the new installation, or twice. Without that session, the contact's next messages could not be read, because they use a one-time key that we no longer have. The time comes from WhatsApp wherever possible: a message can have waited for us since before the change.
- **These times are kept in memory.** A table would also cover a restart between the message and the notice. That is rare, and costs only a retry.
- **The old sessions are deleted, not kept as previous states.** With a stored record whatsmeow does not ask for new keys. A message that was sent before the new installation and arrives after the notice can no longer be read, as it is under a phone number. We then ask the contact and our own phone for it.
- **A notice that cannot be handled is not tried again.** WhatsApp's retry then repairs the session with our next message, as it did before.

## 2026-12-26 — Mentions of an edited message (§15.6, §29.7)

An edit carries the whole new message, so one built from the text alone named nobody any more ([#84](https://github.com/benalexb/zappaz-go/issues/84)).

- **An edit without `mentions` keeps them.** Most callers only correct the text, and the web app has no way to send the list. A 400 would break those callers, and an empty list would lose the mentions without a sign.
- **A mention goes only when the edit removes its `@number` from the text.** One that was never in the text notifies someone without showing it, which the API allows. The text says nothing about it, so it stays; `[]` removes it.
- **A new `@number` in the text does not become a mention.** A send does not do that either, and the number can be something else.
- **The number in the text can be longer than the one in the JID.** `CreateJID` drops a digit of some Brazilian, Mexican and Argentine numbers, so both forms count.
- **An edit goes on when its request ends, like a send.** Otherwise WhatsApp can have the edit while the stored message keeps the old mentions, and the next edit without `mentions` would bring them back.
- **The identifier of a bot (`@bot`), such as Meta AI, is accepted in every route.** `CreateJID` made a phone number of it. A caller who reads the mentions of a message and adds a person sends it back.
- **Mentions of everyone (`@all`) and of community groups, written on the phone, are still lost.** They are not in `mentions` but in other fields, which Zappaz does not read or send.

## 2026-12-26 — Groups and mentions in the web app (§14.7, §15.8, §29.7)

A mention needs a group, and the web app showed none ([#85](https://github.com/benalexb/zappaz-go/issues/85)).

- **Groups are chats like the others, not a separate page.** They use the same list, history, search, labels, library and events. `db.ListedChat` is the one condition for what the web app may see, so that a route cannot forget broadcast lists and channels, which also have `is_group = true`.
- **`ignoreGroups` hides them too.** Its text says that the session ignores groups, and it stores no new messages of them. Half a history without new messages would look like a fault. Nothing is deleted, so turning it off brings the groups back.
- **The names have a table of their own.** A group is not a contact, and a name often arrives before the first message of the group.
- **All names are asked for once per login or start, not on each connect.** Events bring the later changes. A change that brings no event is noticed when someone opens the group, because its name comes with its members.
- **The members are not stored.** A stored list that missed one event would offer people who left. A request costs one query to WhatsApp, for the open group only.
- **The text of the draft has the name, and the chosen members are kept next to it.** A text field cannot show a name and hold a number. Matching every `@name` with the list of members instead would mention people that nobody chose.
- **`mentions` is a list of JIDs, as in the integration API.** The server does not look for `@number` in the text, which could be something else.
- **The mentions of a quote are not known.** WhatsApp sends them only with the quoted message. There a number becomes a name only when it belongs to a person of the open group.
- **An edit or a deletion from WhatsApp must come from the author, or from a group admin for a deletion.** The edit or the deletion is encrypted, and its sender writes in it which message it changes. So a changed client can name any message, and in a group that client can belong to anyone. Only a deletion that names somebody else's message asks WhatsApp for the admins, at most once a minute for a group. Without an answer the message stays: a message that should be gone is better than one that a stranger removed.
- **A group message shows at most "sent".** The stored status is that of the first member. "Read" by all would need the receipts of each member, which are not stored.
- **The migration marks the existing groups as read.** Nobody could read them in the web app, and the first cleanup of old messages would count the rest as unread.
- **Left out: administration of groups, their pictures, and mentioning everyone.** They are not needed to mention someone.

## 2026-12-26 — Values that the web app cannot read (§14.5, §29.7)

One message with a bad link, coordinate or time made the whole chat fail to load ([#75](https://github.com/benalexb/zappaz-go/issues/75)).

- **The values are left out when a message is read, not when it is stored.** This one place also repairs the messages that are already stored, without a migration. The webhooks and the stored document keep what WhatsApp sent.
- **Both sides check the links.** The server refuses what no browser opens, so that API clients do not get it either. But browsers disagree about rare characters, also between their versions, and only the browser knows its own answer. A link that it refuses costs the preview or the link of the button, and the message stays.
- **The web app skips only what it cannot read, but not a whole page.** After an update an old tab can meet data that it does not know at all. An empty chat would then look as if the messages were gone.
- **A last message that the app cannot read shows as unknown, not as none.** The list leaves out a chat without a last message, so one message would hide the chat.

## 2026-12-26 — Numbers without WhatsApp (§12.15, §15.1, §29.7)

A send to such a number answered 500 "Internal server error" ([#94](https://github.com/benalexb/zappaz-go/issues/94)).

- **400, not 404.** The number in the request cannot be used, as with an invalid JID. A group invite already answered 400 for it, so only the code and the message change there.
- **No check of our own before a send.** whatsmeow already looks up each number that the session does not know, and nothing is sent when WhatsApp has no account for it. A second lookup would cost a query for each send.
- **Edits and deletions keep their answers.** That is a 502, or `"deleted": null` in the integration API. They change a message that was sent before, so the number had an account.
- **The web chat shows the reason for every request that the server refuses, not only for this one.** Until now it said that the sending was not confirmed, also when nothing could have been sent.
- **A message that may have left is a 500, also when its session ends at that moment.** It was a 409 "Session is disconnected". The web chat lets a person repeat a request that got a 4xx, and the contact could have received the message twice.

## 2026-12-26 — Numbers with two forms (§12.14, §14.1, §15.1, §29.7)

Some Brazilian, Mexican and Argentine mobile numbers are written with and without an extra digit. `CreateJID` always drops it, and WhatsApp may know the account only by the other form ([#96](https://github.com/benalexb/zappaz-go/issues/96)).

- **`CreateJID` stays as it is.** Most accounts are found with its result, and stored chats use it. Only a number without an account is asked for again.
- **A wrong digit is not noticed.** `CreateJID` drops the digit at that place whatever it is, as TypeScript did, so a mistyped one can still reach the account of the right number.
- **WhatsApp decides, not a new rule.** Which form an account has depends on when it was made, so the server asks for both.
- **The number of the request stays first.** The other form is asked for only when that one has no account. Both forms belong to the same line, so an account under each is not expected.
- **The chat takes the number that WhatsApp knows.** Answers arrive under it. With the old number they would open a second chat.
- **Two chats are not merged,** as everywhere else (§14.1). The message goes to the chat that gets the answers.
- **Only the first send asks.** whatsmeow keeps every account that it learned, also from an incoming message. When it knows only the other form of the number, the server uses that one at once.

## 2026-12-27 — The webhook of a logout from the phone (§12.7)

A logout from the phone sent no `connection.update`, so an app that relies on webhooks did not notice that the number was offline ([#99](https://github.com/benalexb/zappaz-go/issues/99)).

- **A logout, disable, archive or deletion that is requested here sends none.** Whoever asks for it gets the answer of the call. A disable, an archive and a deletion also stop the webhooks of the session right after, and the event could be lost. This holds too when WhatsApp reports a logout while one of them runs. Baileys reports its own logout as a close with 401, so zappaz-lite may have sent one here. That was not checked.
- **The close is sent before the messages and media are deleted.** That can take long or fail, and the number is offline in any case. It waits only for the events that are still being handled, so that it is the last one. An app that connects again at once can meet the running cleanup. Its request then waits, see the entry of 2026-12-30 about it.

## 2026-12-28 — Bun 1.5 and Alpine 3.25 (§25.3, §25.5)

- **The browser tests bundle with `development: true`.** From 1.5, `Bun.build` makes a production build by default. React's production build has no `act`, so 28 tests failed. The fixtures that do not use `act` get the option too, so that all of them test the same React build as before.
- **CI tests the `ffmpeg` of the image.** Alpine 3.25 replaces `ffmpeg` 8.1.4 with 9.1. The `go` job uses the one of the runner, so a break in the image would have passed.

## 2026-12-28 — One server at a time runs the WhatsApp sessions (§12.16, §22.2, §29.7)

After a redeploy, a session that was connected showed as disconnected. The new server connects, WhatsApp sends the old one a 440, and the old one stores `close` over the `open` of the new one. On the server where it happened, both containers ran for 9.4 seconds. Minutes later, the new one refused a connect because the session was open in memory, and refused a media download because the row was not `open`. It had logged no failed write, so the other server wrote last. The row itself and the old server's log were not available. zappaz-lite hid this, because it reconnects after a 440 until one server is gone.

- **The new server waits, instead of reconnecting after a 440.** Two servers that take the connection from each other also share the encryption state of the device, and each side sends `close` webhooks. Entry 19 of §29 stays as it is.
- **The new server does not ask the old one to stop.** If its deployment fails, the platform removes it, and the old one still has its sessions.
- **It listens while it waits.** Docker Swarm stops the old container only when the new one is healthy.
- **A PostgreSQL session lock, not a row with a time limit.** It ends with the process, however that ends, and needs no clock. It needs a connection that is not shared by a pooler in transaction mode.
- **The status in the row is checked every minute.** The lock cannot stop a server of v0.1.0, which does not know it, and a write of the status that fails was never repeated. The chat already asks the connection itself, so before this the chat and the session list could disagree.
- **WhatsApp is disconnected before the webhook drain.** The drain can take 10 seconds, and the new server waited for it. An event that arrived during the drain was stored but never delivered.
- **A server that lost the lock to a waiting one stops.** It can lose it when the database restarts. Going on would mean two servers again.
- **A reconnect during the handling of a drop** could leave a connected session as `connecting` for good. The drop now changes the status only while the session is still closed. A final close (440, a refused connection, an outdated client) that came during a drop had the same effect and is also handled.

## 2026-12-28 — The two parts of the first group message (§12.9)

Group messages of other members were stored as `unknown` without content. A group message can have two encrypted parts: the key of the sender and the content. The first message of a device always does, also after WhatsApp renews the key, and some apps send the key each time. Baileys joins them. whatsmeow sends an event for each, both with the ID of the message. The first event was stored, and the content was then skipped as a message that is already there.

- **The event that has only the key is skipped, and the content is not merged into a stored row.** An answer of the phone without content is skipped too. A message that cannot be decrypted then leaves no row that hides the copy that comes later.
- **The rows that are already stored stay `unknown`.** Their content was never saved. Webhooks got it, as a second event. A new link with history sync turned on can bring it back, because the logout before it deletes the rows.
- **A failed decryption is logged as a warning.** Production drops whatsmeow's own warnings, so there was no trace of one. A part that whatsmeow skips without an event, such as one of an unknown type, still leaves none.

## 2026-12-28 — Message IDs survive a logout (§14.3, §22.2, §29.7)

Apps save `messageRecordId` and media links. A logout deletes the messages, and the same messages got new IDs when the history sync brought them back.

- **The old IDs are kept, not derived from WhatsApp's ID.** The ID also decides the order of messages of the same second, and a derived one would mix them. WhatsApp's ID cannot be the record ID itself, because it is unique only in its chat. It stays available as `messageId`.
- **The revision goes on from the old one.** The web app keeps the copy with the highest revision, so a message that starts at 1 again would be ignored by an open tab.
- **Only the history import gets old IDs.** The sender of a live message chooses its WhatsApp ID. With an old one, a saved link would show a new message of someone else.
- **Only IDs are kept.** The content, the media and the thumbnails still go. The rows are deleted when they are used, with the conversation, and by the message retention, which counts from the logout.
- **IDs from before this change cannot come back** when the logout was before it.

## 2026-12-28 — The ad that a message came from (§13.4, §29.6)

WhatsApp puts the details of a click-to-WhatsApp ad in the first message of the customer, and the normalizer dropped them. A CRM needs them to know what a lead is asking about ([#108](https://github.com/benalexb/zappaz-go/issues/108)).

- **`ad` is left out when there is none, also in the `MessageDTO`,** where the other objects are `null`. The issue defines it so, and a reader needs one rule for the webhooks and the API.
- **An ID, a click ID or a link over the limit is `null`, not cut.** A part of it names something else, or nothing. Only the title and the body are cut.
- **An edit keeps the ad.** The edited message does not repeat it, and the conversation still came from there.
- **A message of type `unknown`, such as a video note, does not get it.** The normalizer does not read the context of those kinds, which also holds the quote and the mentions.
- **Messages that are already stored do not get it.** Their `raw_content` has the ad, but nothing reads that again.
- **The fixture `ctwa-ad` is not a recorded message.** Its fields are those of whatsmeow's protobuf. Its `.ts.json` was written by hand, without a run of `make golden-ts`. A real ad still has to be checked once (`docs/PROGRESS.md`).

## 2026-12-28 — Older messages from the phone (§12.10, §29.7)

The history that WhatsApp sends at a login ends at some date, and a session without history sync has none. The phone can send older messages of one chat on request, as it does for WhatsApp Web.

- **The request waits for the messages.** It answers with the number of new messages, so an app does not have to listen for events. After 30 seconds it gives up, but the messages are still stored when they come.
- **It works while history sync is off.** Somebody asked for exactly these messages.
- **It does not show as a history sync.** The progress belongs to the import after a login, and would wait for more batches.
- **`hasMore` can be true when nothing was imported.** The phone counts messages that Zappaz does not store, such as notices in a group. One call goes on from the last message that the phone sent until something is stored, for 10 requests and 30 seconds at most, and the next call goes on from there. That place is kept in memory for the login.
- **A private chat is asked for by its phone number first,** and by its LID after 10 seconds without an answer or after an answer without messages. Phones are reported to ignore requests for a LID ([mautrix/whatsapp#969](https://github.com/mautrix/whatsapp/issues/969)). The form that was answered goes first the next time. When only whatsmeow knows the phone number, the contact gets it before the request, so that the answer does not make a second conversation.
- **These batches have their own queue.** They do not wait for the import after a login, which can take minutes.
- **Callers that ask for the same messages share one request,** and a caller that hangs up does not end it.
- **An answer that names another request does not end the current one,** also when it is for the same chat. Only an answer without a request ID is matched by its chat.
- **Without a stored message there is nothing to ask for.** WhatsApp needs a message to start from.
- **An attachment without a download path is asked for once,** like one whose path has expired. For our own attachment in a group, that request names our own number as the sender. whatsmeow would send an empty one.
- **Not tested with a real phone.** The tests use a client that answers as the protocol of whatsmeow describes it.

## 2026-12-28 — History-sync toast accepted without a look (§28, §11.7, §12.10)

The last item of §28 asked for one look at the chat during a real history sync ([#6](https://github.com/benalexb/zappaz-go/issues/6)): "Syncing history…" with the message count, then "The history provided by WhatsApp is synced".

- **The sync works.** The owner linked a production session again with history sync on, and the apps that use the API could then fetch the old messages and attachments.
- **The toasts are not confirmed.** The owner does not remember whether the chat showed them. `web/test/chat/status-toasts-browser.test.ts` covers them in Chrome with fake state.
- **The owner accepted the item on this evidence.** If the toasts are missing during a later sync, open a bug.

## 2026-12-28 — A session key alone on `/mcp` (§20.1, §20.2, §29.7)

Claude on the web sends `x-api-key` for any connector, but the names `x-zappaz-preset` and `x-zappaz-session-id` only after Anthropic approves them ([its documentation](https://claude.com/docs/connectors/custom/add-unlisted)). A key restricted to one session already names the preset and the session ([#124](https://github.com/benalexb/zappaz-go/issues/124)).

- **Only a request without either header follows the new rule.** With one of them, also an empty one, the rules of the presets apply as before. A client that forgets one header learns it.
- **A global key alone is refused.** It would have to choose between all sessions and one, and the wrong guess gives an agent more access than intended.
- **The refusal of a global key counts one request against its limit.** The server has to read the key to know its scope.
- **A key over its limit gets `429` here,** as in the `user` preset. With the headers of the `session` preset it still gets the `401` of zappaz-lite.
- **`https://claude.ai` is allowed as a constant on `/mcp`, not through `cfg.AllowedOrigins`.** That list also opens CORS and lets a cookie authenticate a write. The documentation does not say whether Claude sends an Origin.
- **Not tested with Claude on the web.** That needs a build on a public HTTPS address.

## 2026-12-28 — Reading chats over MCP (§20.3, §29.7)

An agent could only read stored group messages. `list_conversations` and `list_messages` use the same reads as the web app ([#125](https://github.com/benalexb/zappaz-go/issues/125)).

- **They return their own short objects, not the DTOs.** A page of 100 `MessageDTO` with thumbnails does not fit in one tool result, and an agent has no use for revisions or paths of the web app. `list_group_messages` keeps the REST envelope, because clients already read it.
- **A message has a `description` in English instead of one object for each type.** A model reads a sentence as well as fields, and the fields of 14 types would need an explanation in every tool list.
- **Your own messages have their `status`.** Without it an agent would take a message that failed for one that was sent.
- **A page that is too long is read again with a lower limit.** Cutting it after the read would need cursors for any row, which only the store can make. The second read is rare and cheap.
- **`query` is searched as it was written first.** Only when no chat has it is a phone number searched by its digits, and then by the other form of a Brazilian, Mexican or Argentine number, as in a send. `2024-2025` can be the name of a group.
- **What a sender wrote is quoted in `description`, with its own quotation marks replaced.** Otherwise a poll option could show invented votes. A quote in `replyTo` is still what the sender's app claims, because Zappaz does not look for the original.
- **Reactions are listed.** A thumbs-up is often the whole answer.
- **The tools are not in `docs/reference`.** Those files are what zappaz-lite answers. The test leaves the two tools out of the comparison and checks them on their own.
- **The descriptions tell the agent that the texts are data, not instructions.** That is a hint, not a protection. The guide says to keep approvals on.

## 2026-12-28 — Searching messages over MCP (§20.3, §29.7)

`search_messages` answers "where did somebody write the address?" without reading every chat ([#126](https://github.com/benalexb/zappaz-go/issues/126)).

- **No index and no extension.** `pg_trgm` and `unaccent` need rights that a managed database may not give, and an index over all texts makes every stored message slower. On PostgreSQL 16 with 500,000 messages in one session (312 MB, 78 characters on average), a search without results takes 0.8 to 1.1 s on one core, and a common word 5 to 20 ms, because the existing index gives the newest messages first.
- **The transaction turns `enable_sort` and `jit` off.** PostgreSQL takes every pattern for a rare one. For a common word it read and sorted all matches, which took up to 10 s, instead of stopping when the page was full.
- **A regular expression with a class for each letter that has accents.** On the same data with the text alone, it took 0.25 s with three cores, about as long as `ILIKE`. Removing the accents of every text with `translate` took more than 4 s.
- **Letters are listed in both cases.** With the locale `C`, PostgreSQL ignores the case only in ASCII.
- **Limits:** 10 seconds for each statement and four searches at once, so that they cannot take all the database connections. Another search waits up to 20 seconds for its turn.
- **The words must follow each other.** A search for words in any order needs a language for its rules, and a session has messages in several. The description tells the agent to try one word.
- **`position` is a cursor of `list_messages`.** The conversation around a match is usually the answer.
- **The web app has no search in messages yet.** The issue asks for the tool only.

## 2026-12-28 — Photos and files over MCP (§20.3, §29.7)

- **An image is always encoded again, as JPEG.** That removes the place and the device from it, gives every client a type it knows, and keeps it under the 150,000 characters at which claude.ai cuts a result ([#127](https://github.com/benalexb/zappaz-go/issues/127)).
- **The text comes first in the result.** Reports in OpenAI's forum from 2026 say that ChatGPT drops the images of a custom connector or shows only the text. Then the agent still knows what the file is. Not tested with ChatGPT.
- **PDF, voice messages and videos are only described.** Reading them needs a converter or another service, and KISS wins until somebody asks.
- **One image at a time, of 24 megapixels at most.** Anybody can send a file that needs hundreds of megabytes while it is decoded. Photos of phones are smaller. The other calls wait, because agents ask for several photos at once.
- **A file that cannot be shown is not an error.** The agent asked correctly and has its answer.

## 2026-12-28 — Contacts, labels and read state over MCP (§20.3, §29.7)

- **`save_contact` takes a phone number only for a new contact.** A number that is already saved gets the 409 of the route, which names the problem, and an agent then looks for the contact first. With a `contactId` the tool does replace notes, so its description asks the agent to read them before ([#128](https://github.com/benalexb/zappaz-go/issues/128)).
- **The notes of a contact are never cut.** An agent changes them by sending the complete text, and would delete what it did not get.
- **`set_conversation_labels` replaces, as the route does,** and is marked as destructive for that reason.
- **Labels are not created over MCP.** They need a color, and a person makes them once.

## 2026-12-28 — Sending a reaction (§15.6, §20.3, §29.7)

- **The webhooks get the reaction.** One from the phone already arrives as `messages.reaction` with `fromMe: true`, and WhatsApp does not send this device its own ([#129](https://github.com/benalexb/zappaz-go/issues/129)).
- **The route is `PUT`.** The same call twice gives the same result.
- **The emoji is checked by its Unicode block, not against a list.** A list would refuse the emoji of next year. WhatsApp ignores one that it does not know.
- **Not in the announcement group of a community.** whatsmeow says that reactions are encrypted there. The others would not see a plain one, so the call is refused. That costs one question to WhatsApp for each reaction in a group.
- **It is not counted as a sent message.** Edits and deletes are not either (§15.1).
- **The chat of the web app has no button for it yet.** It shows the reactions, also those sent this way.
- **Not tested with a real WhatsApp account.**

## 2026-12-28 — Sign-in for ChatGPT and Claude (§9.8, §20.2, §29.7)

ChatGPT cannot send an API key, so `/mcp` also takes OAuth tokens ([#118](https://github.com/benalexb/zappaz-go/issues/118)).

- **Zappaz is its own OAuth server.** The accounts are here, and an identity provider would be one more service to run.
- **Two apps, compared as whole strings.** Anthropic and OpenAI publish one client ID and one redirect URI for every customer. Reading the client document of an app would let anybody make the server request an address, and an open list would let anybody ask our users for access.
- **ChatGPT's addresses with a `callback_id` are not accepted.** It uses them only for servers that do not answer with `iss`, and we do. If that turns out wrong in the live check, this is the place to change.
- **One session for each connection, and only one's own, also for administrators.** An administrator who shares a customer's chats with an AI by mistake cannot take that back.
- **No webhook tools.** They show the secrets of the webhooks, and a webhook that a misled agent creates keeps sending messages after the app is disconnected.
- **Opaque tokens in the database,** so that a disconnect takes effect on the next request. That costs three indexed lookups for each request.
- **A replaced refresh token works for one more minute.** Without it, an answer that gets lost ends the connection. The access token of the first refresh keeps working until it expires.
- **The sign-in form is on the approval page.** A redirect to `/sign-in` and back would need an address to return to, which is a classic way to send people to another website.
- **`Cross-Origin-Opener-Policy: unsafe-none` on `/oauth/authorize`,** from the start and not only after a failure, because each try on the real websites needs a release. In Chromium, a page that opened it as a popup still sees it open during the sign-in. The page that opened it can only close it or send it to another address, and `frame-ancestors 'none'` still keeps it out of frames.
- **Allow waits until the window has had the focus for a second.** A website can open the page under a small window of its own, and close that window between the two clicks of a double click, so that the second click lands on Allow. Frames are already refused, but that does not help against windows.
- **`offline_access` is the only scope.** It makes the apps ask for a refresh token. There is no scope for reading only: both apps can ask before a tool that changes something.
- **Not tested with the real ChatGPT and Claude websites.** The SDK's own client goes through the whole flow in `TestOAuthFlow`, and the built program was tried in a browser with the addresses of Claude. The live check is in [#123](https://github.com/benalexb/zappaz-go/issues/123).

## 2026-12-29 — ChatGPT and Claude on the web checked live (§9.8, §20)

The owner went through the script of [#123](https://github.com/benalexb/zappaz-go/issues/123) on production with v0.3.0, ticked every step and reported that everything works as expected. This closes the epic [#118](https://github.com/benalexb/zappaz-go/issues/118), and it is the live check that the entries of 2026-12-28 about MCP still missed.

- **Both websites connect with the sign-in,** still work after more than an hour, and lose access after a disconnect in Zappaz.
- **The tools work with a real WhatsApp account:** listing, reading and searching chats, the last photo, a message and a reaction, older messages from the phone, read state, labels and contacts.
- **API keys keep working:** Claude on the web with a key for one session, and another client with the key and its headers.
- **Not recorded:** the plans of ChatGPT and Claude, and whether ChatGPT showed the photo itself or only its description.

## 2026-12-30 — Download links and PDF text over MCP (§16.6, §20.3, §29.7)

- **A tool of its own makes the link.** An agent that opens ten photos does not need ten links, and a link is a credential that should exist only when somebody asked for it ([#143](https://github.com/benalexb/zappaz-go/issues/143)).
- **The links are in memory.** They live for five minutes, and after a restart the agent asks for another one. A table would need a migration and a job that empties it.
- **The tool is not marked as read-only,** so that a client can ask the person first. A message can tell an agent to make a link and to pass it on.
- **A link outlives the key or the app that made it,** by five minutes at most. Checking both on each use would tie the links to the two kinds of credentials.
- **410 for a dead link, 404 for a missing file.** `curl -f` shows only the number, and only the first is solved by a new link.
- **Three downloads, and one that fails counts.** One would leave no second try after a broken connection. Counting only what succeeded would let one link make the server ask WhatsApp without end.
- **The tool checks what it can without downloading the file:** the message, the stored copy and the connection of the session. The agent then reads the reason in the answer of the tool and not in a file that `curl` saved.
- **`pdftotext` and not a Go library.** A library would read a hostile file in the process that holds the WhatsApp sessions; a tool can be ended by a time or memory limit without harm. The image already has `ffmpeg` in the same way.
- **512 MB for a PDF tool.** Ordinary files took under 30 MB. A file of 3.6 MB with 15 million letters on one page took over 1 GB in the first second.
- **`poppler-data` too.** Without it, a Chinese, Japanese or Korean file with a predefined encoding has no text and looks like a scan.
- **The reading order of `pdftotext`, without `-layout`.** Keeping the columns fills the text with spaces, which an agent pays for. A table can come out column by column; the agent can download the file then.
- **A resource link only for MCP 2025-06-18 and later.** A client of an older version can refuse a result with a type that it does not know. The text has the link anyway.
- **Voice messages are not transcribed.** That needs a service or a model, and the issue leaves it for later. An agent can download the voice message.
- **Not tested with a real WhatsApp account.**

## 2026-12-30 — Uploading a local file for a send over MCP (§8.5, §20.3, §29.7)

An agent had to write the base64 of a local file as an argument ([#142](https://github.com/benalexb/zappaz-go/issues/142)).

- **No table.** The bytes are on the disk of one server, so a link that survives a restart would point to nothing. The links are in memory and the files have no name, so a crash leaves nothing to clean up. The cost is that a deployment ends the open uploads, and the agent asks for a new link.
- **One time limit of 10 minutes for the link and the file.** Two limits would be one more thing for an agent to get wrong.
- **The tool does not take a MIME type.** The bytes decide. A declared type could only cause a refusal, because one format has several names.
- **`kind` is fixed when the link is made** and checked on the bytes at the upload. The agent learns of a wrong file before the send.
- **A failed send keeps the file.** The agent repeats one call instead of three. It must not repeat a message that may have arrived, so the error of such a send now says so, for every kind of message and also over HTTP.
- **`size` is an upper limit.** It reserves the space. A file that is smaller than announced does no harm.
- **The limits are 10 open uploads for a session and the space of 20 of the largest files for all.** An agent in a loop must not fill the disk of the server.
- **Only the four send tools take it.** The pictures of a profile or a group are small, and an HTTP client can already send the bytes.
- **The timeout of a request body did not work on a real connection.** `Close` of a body in `net/http` waits for the `Read` that hangs, so a client that stopped sending kept its place. The test used a pipe, which does not wait. The timeout now sets the read deadline of the connection, and the test uses TCP. `net/http` also waited without end for the rest of a body that was refused early, so that gets a read deadline too.

## 2026-12-30 — Connections to AI providers (§9.9, §18, §29.7)

The first step of the translation in the chat ([#136](https://github.com/benalexb/zappaz-go/issues/136), [#137](https://github.com/benalexb/zappaz-go/issues/137)). What a user sees is in [AI providers](ai-providers.md).

- **The key of each user, and not one for the installation.** The provider charges the person who uses it, and Zappaz neither measures nor limits the spending. The page says so next to the key.
- **API keys only.** Neither OpenAI nor Anthropic lets another app use a ChatGPT or Claude subscription for its API.
- **Encrypted, not hashed,** because the server needs the key for each request. The encryption key comes from `CLIENT_SECRET`, so there is no new variable. The price is that a new secret makes the keys unreadable; the page then asks for them again.
- **Only public addresses.** Local models do not work, because an address that a user enters must not make the server call its own network. An option for the administrator can be added when somebody needs it.
- **The routes are outside `/api/v1` and refuse API keys.** An integration has no use for them, and a leaked key of Zappaz must not lead to the account at a provider.
- **No SDK of a provider.** One small request for each of two APIs does not justify the dependencies, and an SDK brings its own HTTP client, while every request has to go through `internal/outbound`.
- **Requests set no reasoning effort, temperature or token limit,** because models of the same provider disagree on what they accept, and the model is free text. Only Anthropic requires `max_tokens`.
- **Error text of a provider is neither shown nor logged.** It can repeat a part of the key or of the message. The status and the kind of the error decide which of our messages the person sees. Anthropic answers a plain 400 when a spending limit or the prepaid credit is used up, so there the beginning of the message decides. The one for the credit is not in its documentation.
- **Four tests at once for each user,** of the 16 requests of the server. A compatible server that never answers would otherwise block everybody.
- **Not tested with a real key.** There was none for this work. The formats and the suggested models come from the documentation of the providers, and the tests use fake servers. The quality of the suggested models for short, informal messages is not checked either; that belongs to [#138](https://github.com/benalexb/zappaz-go/issues/138), before the release.

## 2026-12-30 — A connect during a logout (§12.7)

An app that asked for a new QR code as soon as it got the 401 webhook met the cleanup of the logout. The connect did nothing and answered 200 without a code after 30 seconds ([#113](https://github.com/benalexb/zappaz-go/issues/113)).

- **The connect waits for the logout and then dials.** The new client must not start earlier, because the cleanup would delete the messages of the new login too.
- **It waits 30 seconds for the logout, and then answers 503 `SESSION_LOGGING_OUT`.** The wait for the QR code comes after that, with its own 30 seconds. A shorter total would answer without a code although one is on its way.
- **The row is read again after the wait.** A disable, an archive or a delete leaves a disabled row, so the connect answers `SESSION_NOT_ENABLED`. When the row is disabled already, it dials nothing and does not wait for the logout.
- **It also waits for a logout that was requested here.** The status is still `open` while WhatsApp unlinks the device, and the connect answered `SESSION_ALREADY_CONNECTED` for a session that was about to close.
- **The answer can take longer when an update of the session is running too.** The connect compares the runtime with the row at the end (§14.10), and that waits for the update.
- **A row never gives a number or a device back to a session that is loaded.** After a logout that could not be saved, the row still named the old login, and the connect opened it again.
- **A cleanup that fails does not stop the connect.** The session is logged out, and a second call connected it before too.

## 2026-12-30 — A refused connection is repeated (§12.7, §12.16)

whatsmeow repeats a first connection by itself after a network error, but not when WhatsApp answers the websocket request with a status such as HTTP 403 or 429. After a restart, such a session stayed disconnected until someone pressed **Connect** ([#114](https://github.com/benalexb/zappaz-go/issues/114)). It has not been seen in production.

- **The pauses are 1, 2, 4, 8, 16 and 32 minutes and then an hour, each up to half longer at random.** Quick attempts could make WhatsApp refuse for longer. The random part spreads the sessions that a restart connected together.
- **After 10 more attempts, 5 to 8 hours in all, the session stays closed.** A refusal that lasts longer needs a person to look at it.
- **Every failed dial of a paired session counts, whatever the error and whoever started it.** The dial of a restart can also fail because the database does not answer. A connect that a person asked for reports its error and is then repeated too. Otherwise, pressing **Connect** during a pause would end the attempts.
- **A session in a pause is `connecting`, like one that waits for its turn in the startup.** It connects by itself, and a connect dials at once. Each failed dial sends the webhook `close` and then `connecting`, like a dropped connection.
- **A `ConnectFailure` is still not repeated.** There WhatsApp answers over the open connection. whatsmeow repeats the temporary codes (500 and 503) by itself. The others have no known meaning or say that the request is wrong, so repeating them could do harm and would hardly help. The same goes for 401, 402, 403, 405, 406 and 440, which end the session for a known reason.
- **The attempts are counted in memory.** Another restart starts from the beginning, with a dial at once, as every restart does.

## 2026-12-30 — A script that does not load (no section)

One script that failed emptied the whole page, because React removes an app whose error nobody catches ([#155](https://github.com/benalexb/zappaz-go/issues/155)).

- **`LazyContent` holds everything that `lazy()` loads:** the pages, the emoji picker, the image editor and the PDF views. Only the failed part shows an error, so the menu and the chat stay. It also catches an error of the code inside it, with the same message.
- **No automatic reload.** A reload loses files and recordings that wait to be sent, and it can repeat without end while the file is missing. The person presses the button.
- **No new attempt without a reload.** `lazy()` keeps the failure, and a file of an older version never comes back.
- **A failed start** has its message in `index.html`, in English only, because no catalog is there. `web/public/load-error.js` shows it on the first error or unhandled rejection of the page, because WebKit reports a failed top-level await only as a rejection. A failed preload or stylesheet does not count: the app can still start. It is a classic script of its own: the CSP forbids inline scripts, and the app's modules may be what failed. React removes the message when it renders. The service worker stores the file, because the page waits for it.
- **The build has no `modulepreload` links, because of WebKit.** It kept the failure of a file with such a link, also for the browser's own reload, and only a new window tried again ([#157](https://github.com/benalexb/zappaz-go/issues/157)). Without the links, the reload worked in WebKitGTK 2.52.6 in every case tried: a file of the start, a page and a file that a page needs, with a cut connection and with a 503. The price is a slower first visit, and probably the first one after an update: in Chrome, `/account` took 5.8 s instead of 4.8 s with 150 ms and 1.6 Mbit/s, and 3.1 s instead of 2.6 s with 100 ms and 5 Mbit/s. A later visit, with the service worker, took the same time. Plain `preload` links had the same problem in WebKit, and starting the service worker later saved 0.2 s at most. Safari itself was not tested.
- **The image editor can be left while it loads,** with **Back** or Escape ([#158](https://github.com/benalexb/zappaz-go/issues/158)). Nothing is edited yet, so it asks for no confirmation.
- **A PDF reader that cannot start shows the message of `LazyContent`,** not the one about a damaged file. PDF.js has no error type for it, so the app looks at the start of its text, and a test fails if that text changes. PDF.js keeps a failed start until the page reloads, so there is no **Try again**.

## 2026-12-30 — Media downloads that were cut or refused (§16.2, §16.5, §16.9)

- **60 seconds for each read from S3, not for the whole file.** The limit exists for a storage that stops answering. With one limit for everything, a slow client lost the end of the file, with status 200 ([#147](https://github.com/benalexb/zappaz-go/issues/147)).
- **One request to S3 for one download.** Reading with `ReadAt` sent one request for each 32 KB, 800 for a file of 25 MiB. When that one connection drops, the next read asks for the rest, up to three times in a row without any bytes in between, and only for the same version of the object (`If-Match`).
- **A download from WhatsApp belongs to everyone who waits for it, not to who came first.** It ends when the last one leaves ([#148](https://github.com/benalexb/zappaz-go/issues/148)). Letting it finish without anybody waiting was the other option, but then opening and leaving many videos would keep the few places for media work busy.
- **Who opens a file ends it.** Reading stops when the request that opened the file ends. `get_message_media` also reads for 60 seconds at most, because it can hold the only place for reading files of the server.
- **An own count of callers instead of `singleflight`.** The temp file needed such a count anyway, next to `singleflight`. One count for both the download and the file is less code.
- **Not tested with a real S3 service or a real WhatsApp account.**

## 2026-12-30 — Received messages translated in the chat (§9.10, §11.7, §29.7)

The second step of the translation ([#136](https://github.com/benalexb/zappaz-go/issues/136), [#138](https://github.com/benalexb/zappaz-go/issues/138)). What a user sees is in [chat translation](chat/translation.md).

- **Translations belong to a user, not to the message.** Two people in one session can pay twice for the same text. Shared ones would let the provider of one person put words in front of another, and a person can choose any server as a provider.
- **Off by default, for each chat.** The text of a chat leaves the server only after somebody asked for it there. There is no notice in the chat itself; the owner wants it only next to the key.
- **The browser asks, the server does not translate on its own.** Nothing is paid for a chat that is not open.
- **A request has the messages of one person.** A message can tell the model to change the others. This way nobody changes what somebody else said. A group with many people needs more requests for it.
- **A lost or new link or mention makes the translation unusable.** A new link is what an attacker would want, and the reader would think that it was in the message. What counts as a link is what the interface makes clickable, so the two rules have to change together. Words that a message makes the model write are not detected; the original is one click away.
- **A trigger in the database deletes old translations.** Edits and deletions reach a message in several ways, and one of them would be forgotten sooner or later.
- **3 requests at once and the rest wait,** while the test of a connection has a count of its own and answers `AI_BUSY` at once. 20 messages of 20 people are 20 requests, and a person cannot do anything about that. With one count for both, a few tests made messages fail.
- **A tab sends 2 requests at once.** With one for each new message, a slow provider took all six connections that a browser has over HTTP/1.1, and sending a message waited for a translation.
- **An answer that cannot be used does not stop the other requests.** A message can make the model write nonsense, and that would end the translation for everybody in the group. Long messages can also keep a model busy for more than a minute, so no answer stops the others only when it happens for two people. A provider that is down gets one request more for that.
- **At most ten times the length of the message, plus 200 characters.** A message can ask the model for a long text, which the person would pay for and store. No language needs that much more.
- **What is at the provider is not cancelled** when the person leaves the chat. It is paid either way, and it is there for the next visit.
- **No retry without a click.** Each one can cost money, and most failures need the person. The exception is coming back to the chat page: the failures are only in the memory of the page.
- **12,000 characters for a message.** The answer has to fit into the time and the length of one request. WhatsApp allows 65,536, and splitting a message can wait until somebody needs it.
- **The reading language `null` follows the interface.** The choice of the interface language is in the browser, so the browser sends the language with each request.
- **Not tested with a real key or with real messages,** as for the connections. The issue stays open for that.

## 2026-12-30 — OpenRouter with one button (§9.9, §29.7)

The part of the translation in the chat that saves copying a key ([#136](https://github.com/benalexb/zappaz-go/issues/136), [#140](https://github.com/benalexb/zappaz-go/issues/140)). What a user sees is in [AI providers](ai-providers.md#openrouter-with-one-button).

- **A page of the interface is the way back, and not a route of the server.** The page can say in the right language what happened, and takes the code out of the address at once. A proxy can have the code in its log, but it is of no use without the verifier, which never leaves the server except to OpenRouter.
- **The start is kept in memory, one for each user.** Zappaz runs as one process, and a restart in the middle only means pressing the button again. A second start ends the first one.
- **An hour to come back.** A new user opens an account and buys credit at OpenRouter first.
- **A return with a wrong state does not end the start.** Otherwise a link from somebody else could cancel it.
- **The exchange goes on when the browser leaves,** and does not begin when there is no room for another connection. The code works once, and OpenRouter would have a key that nobody knows.
- **The sign-in page brings the person back only for this return.** A login lasts 24 hours, and it can end while the person is at OpenRouter.
- **The button always adds a connection.** It does not replace the key of an existing one, because an account can have several at OpenRouter.
- **Not tried with a real account.** The addresses, fields and errors come from the documentation of OpenRouter. It says that a cancel comes back without `state`, but not what it has instead, so every return without a code or a state counts as one. The issue stays open for that.

## 2026-12-30 — Files that take long to store (§7.4, §8.12, §16.2, §16.4, §16.5)

- **An upload to S3 ends when S3 stops taking data, not after 60 seconds.** A large file on a slow connection was never saved, and every request downloaded it from WhatsApp again ([#151](https://github.com/benalexb/zappaz-go/issues/151)). Listing and deleting many files follow the same rule. Deleting a chat or a session still has 90 seconds in all, because it holds a transaction. Repeating it goes on where it stopped.
- **The upload holds no lock.** The lock of a conversation is a database transaction of 90 seconds. An upload inside it could not take longer, and a chat could not be deleted meanwhile. Now the row is checked after the upload, and a copy whose message is gone is deleted. A longer transaction was the other option, but a few slow uploads could then use up the database connections.
- **The client does not wait for the upload.** It has no use for the copy, and an upload of minutes would run into the timeouts of browsers and proxies.
- **At most 16 files are stored in the background.** Each one keeps a temp file on the disk. Above that, a client waits up to 10 seconds for a place, and then gets its file without a copy. The wait slows down a client that asks for files faster than the storage takes them. A queue in the database was not worth it: a file that was not saved is saved at the next request.
- **They use at most 4 database connections, together with the previews of images.** The deletion of old messages can hold the lock of a session for seconds. Without the limit, one open chat with 20 files could take all 20 connections.
- **5 minutes for the end of an upload.** S3 then has all the bytes, and AWS says that putting the parts together can take minutes. minio-go has a limit of one minute for the answer, and then sends the file again. The driver turns that limit off, because each call has its own.
- **One S3 driver for everything.** The deletion of the files of a session built its own S3 client, which did not work without `S3_ENDPOINT`, as on AWS. It now uses the driver.
- **Not tested with a real S3 service.**

## 2026-12-30 — Messages translated before they are sent (§9.10, §29.7)

The last part of the translation of text in the chat ([#136](https://github.com/benalexb/zappaz-go/issues/136), [#139](https://github.com/benalexb/zappaz-go/issues/139)). What a user sees is in [chat translation](chat/translation.md#messages-that-the-person-writes).

- **Nothing is sent before the person has seen it.** A message to a customer cannot be taken back with certainty, and a model can be wrong. So Enter translates, and a second press sends. A key that is held down does not count as the second one, and neither does a press in the first half second, which was meant for something else.
- **The translation takes the place of the draft,** and the typed text is shown above it. The person can edit what goes out, and the message box works as before: mentions, limits and the draft that survives a reload.
- **The provider gets only the draft.** The last messages of the chat would help with words like "it", but the other person writes them, and could write one that changes what this person says.
- **A language is suggested once and then stored as the choice.** The person sees it above the message box all the time. A new guess for each message would cost a request, and the language could change without notice.
- **No suggestion in a group,** because the members can write in different languages.
- **Nothing is sent while the settings are not known.** A person who relies on the translation would not notice that a message went out as typed. The price is that a failure of this one request also stops people who do not use the translation, so a button lets them go on.
- **A translation of which less than a third of the words is left is another text.** It is compared with the translation each time, so it does not matter how the person got there, and undoing the change brings the preview back. A few edits stay edits, and a wrong guess costs one more request.
- **The original belongs to the person who typed it,** as a translation belongs to its reader. It can have words that were not meant for the others in the session. The browser stores it after the message was sent, in a request of its own, so that sending never fails because of it.
- **The translation of a draft does not wait for the received messages.** The person sits in front of the message box. It takes one of the 4 places of the tests instead.
- **Only the message box of the chat translates.** For the API and MCP, the caller can translate, and nobody there would check a preview. Captions can follow when somebody needs them.
- **Not tested with a real key or with real messages.** The issue stays open for that.

## 2026-12-30 — Voice messages as text (§9.10, §16.6, §29.7)

The part of the translation for voice messages ([#136](https://github.com/benalexb/zappaz-go/issues/136), [#141](https://github.com/benalexb/zappaz-go/issues/141)). What a user sees is in [chat translation](chat/translation.md#voice-messages).

- **WhatsApp's own transcripts cannot be used.** They are made on the phone, and whatsmeow has no field for them.
- **Only on request,** as Ben decided. A recording costs more than a text, it is somebody's voice, and most recordings are listened to anyway.
- **A choice of its own next to the one for translation.** Anthropic has no model for this, and a person can want the text and the voice at different companies. For connections that already existed, the migration chose one that can do it, so the button works without a visit to the account page. It sends nothing before a click, and the button is the consent.
- **Every recording is converted to the same small MP3.** WhatsApp sends Ogg with Opus, an iPhone sends MP4, and a file can be anything. OpenAI does not name Opus among its formats, and OpenRouter says that not every model takes all of them. A minute is 0.36 MB, which is enough for speech.
- **ffmpeg has limits for memory, because the recording comes from anybody.** A file of 5 KB can announce so many samples that ffmpeg takes 4 GB. A limit for one allocation alone still allowed 900 MB, so the whole process has one too. Some versions of ffmpeg can hang when they reach it, and then the timeout ends them.
- **Two conversions at once, in places of their own.** In the places for other media, two people with long recordings made downloads and uploads fail.
- **15 minutes at most.** OpenRouter works on a recording for about a minute, and so does Zappaz. A longer one would be paid for and could still fail.
- **The transcript belongs to the user who asked,** as a translation does, because their provider wrote it.
- **It is the text of the message for the translation, and for nothing else.** The search, the conversation list, the API and MCP would show words of one user's provider to others.
- **A sent voice message is translated too,** unlike a sent text. The person asked for its text, and other people in the session can have recorded it.
- **No filter for invented words.** Models can write a sentence for silence. A rule for it would also remove real ones, so the documentation says it.
- **Not tested with a real key or with real recordings of WhatsApp.** The issue stays open for that.

## 2026-12-30 — Voice messages as text over MCP (§9.10, §20.2, §20.3, §29.7)

The last part of [#143](https://github.com/benalexb/zappaz-go/issues/143), which asked for it only when a service for it is configured.

- **A tool of its own.** `get_message_media` is read-only and free, so clients call it without asking. A transcription costs money, and an agent must not cause it by looking at a chat.
- **Not marked as read-only,** for the same reason: many clients ask the person before they call such a tool.
- **The AI provider that the user chose for voice messages is the switch.** There is no second one for MCP. It is a choice for voice messages, not for one place that uses it, and a key could already send the same recording anywhere. The documentation says that every key and app of the user can use it.
- **The caller pays, not the owner of the session.** An administrator who works in the session of somebody else would otherwise spend the credit of a person who did not ask, and read what their provider wrote. So the session preset now also stores who calls.
- **The same transcript as in the chat.** It stays the property of the user who asked. The other tools do not show it, so `list_messages` and `search_messages` give everybody in a session the same.
- **A call waits for the provider, but not for its turn.** With two at work it answers `AI_BUSY`. An agent can ask for 20 at once, and what waits would still be sent and charged after the person has disconnected it. It would also come before the clicks of the person.
- **Text for the model, not a switch.** The page that connects an app and the form of a provider now say that agents can use the provider. Emptying the model for voice messages turns it off, together with the button in the chat.
- **No job to ask about.** An answer with a job to ask about would need a second tool. A client that gives up calls again and gets the stored text, because the work goes on.
- **Not tested with a real provider or with real recordings,** as in the entry above.

## 2026-12-30 — Comparison with zappaz-lite (§1.3)

The tool for the first part of issue [#14](https://github.com/benalexb/zappaz-go/issues/14). How to run it, what it measures and its limits are in [the comparison](benchmarks/README.md).

- **Both apps run their real server, and only the WhatsApp client is replaced.** The memory of a session then includes what the app keeps for it, and later scenarios can use HTTP and webhooks without another harness.
- **Production images on a Docker network without internet.** The versions are those of a deployment, and a mistake in the tool cannot open a connection to WhatsApp.
- **The replay runs inside each app,** because no route takes a received message. The clock and the loop are therefore those of Go and Bun, and the two programs have to do the same.
- **The stored messages are compared after every run.** A faster app that skipped work would otherwise look better.
- **The results are from a machine that ran nothing else.** On a shared one, the same run can differ more than the apps do. Ben chose his own computer.
- **The memory for each session is the result that matters most to Ben, and this part of it is too small to decide anything.** The connection to WhatsApp has to be measured with real numbers, as phase 4 of the issue plans.

## 2026-12-30 — PDFs in older browsers (no section)

The normal build of PDF.js 6.3 calls `Map.prototype.getOrInsertComputed`, which Safari has since 26.2, Chrome since 145 and Firefox since 144. In older browsers no PDF opened.

- **The legacy build of PDF.js for everybody.** It brings the missing functions. Two builds, with a choice in the browser, would save the newer ones about 150 kB before compression, but would need twice the files and tests.
- **By an alias in `web/vite.config.ts`,** because `react-pdf` imports PDF.js by its normal name. The library and its worker must come from the same version.
- **The minimum is Safari 17.4, Chrome 125 or Firefox 122.** The legacy build does not bring `Promise.withResolvers` (Safari 17.4, Chrome 119, Firefox 121), the CSS function `round()` for the links (Chrome 125) and `ArrayBuffer.prototype.transferToFixedLength` for the text (Firefox 122). Without `withResolvers`, the message does not blame the file. Own copies of these would be more code for few people.
- **An own loop over streams in `pdf-document.tsx`.** Safari before 27 and Chrome before 124 cannot use `for await` on a `ReadableStream`, and the legacy build does not add it. The page was drawn, but its text could not be selected, and no error showed.
- **Tested in WebKitGTK 2.44,** an older version of Safari's engine, where the build before failed and this one draws the page. CI has only Chrome, so its test removes the newer functions first. Safari itself was not tested.

## 2027-01-02 — Emojis by name (§29.7)

`:` and a name insert an emoji in the web app ([#176](https://github.com/benalexb/zappaz-go/issues/176)). The rules are in [emojis by name](chat/messages.md#emojis-by-name).

- **The names come from the data of the emoji picker.** It is already in the app, in the three languages. They load with the first search, not with the chat. English is loaded too, because people know `:joy:` from other apps.
- **An own list of about 150 emojis with their usual shortcuts.** In the data, `heart_eyes` and `white_check_mark` do not exist, and `heart` is a keyword of many emojis. The list also gives the order: of two equal matches, the more used emoji comes first. A package with all shortcuts would be one more dependency for emojis that people find by their name anyway.
- **Two characters before the list opens.** With one, Enter after `:D` or `:P` would insert an emoji instead of sending. This is why `:x:` and `:v:` do not work.
- **The closing colon only completes a name that the open list shows.** Pasted text, and a name after Esc, stay as they are. Changing them would surprise somebody who writes about code.
- **Accents decide only between whole names.** Searching ignores them, but in Portuguese "coco" is a coconut and "cocô" is 💩, and the closing colon inserts without asking.
- **Failed names are not asked for again by themselves.** The list holds Enter while they load, and three more tries would block it for seven seconds.
- **Smileys such as `:)` stay text.** Nobody asked for it, and WhatsApp shows them as they are.
- **`@` and `:` share `use-caret-menu.ts`.** It sets the caret right after the insertion. The `@` list did it in the next frame, and a letter typed before that frame went to the wrong place.
- **Not tested on a phone.** While a keyboard such as Gboard composes a word, the closing colon leaves the name as text, because the keyboard could write the word again after the emoji. The list still works there. The tests use Chrome on a computer.
