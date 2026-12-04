# Progress

Updated: 2026-12-03

## Milestone

M8 code is done. Chat content, API binary and base64, and `GET /api/v1/media/limits` are mounted. Retrieval, storage, download, ranges, thumbnails, base64 and orphan cleanup are in. The minute cleanup loop and the hourly orphan reconcile stay with the §22 jobs in M11. `make check` exited 0 on `9fb9255`: generate clean, lint 0 issues, `go test -race ./...` green, frontend 382 pass, 8 skip, 0 fail. Manual media load stays human. Do not restart the running `make dev`.

## Done

- M0: module, config, logging, jsutil, clock, apperr, validate, `zappaz version` / `healthcheck`, architecture test, CI, Makefile.
- M1: `00001_init.sql` (goose up and down), pool, `InTx`, error mapping, advisory-lock keys, `zappaz migrate` (goose then whatsmeow), `testdb.New`, fixture builders.
- M2: HTTP platform (§8) and authentication (§9). `zappaz serve` listens, migrates, bootstraps the admin and shuts down on SIGTERM. `zappaz create-admin` inserts an administrator.
- M3: event bus, native WebSocket, React app. `make check` was 325 frontend pass, 8 skip, 0 fail.
- M4: WhatsApp engine lifecycle, QR render, JID helpers, session routes (§12.1–§12.7, §12.11, §12.14, §12.16, §14.10, §19.2). Dispatch, send, history sync, calls and media download are not in this milestone. `connection.update` is log-only until M9.
- M5 (in progress): versioned `raw_content` (§12.8), content unwrap (§13.3), vCards (§13.9), `Normalize` (§13.4–§13.8, §13.11), `HasWhatsAppLink` (§13.10), and chat-store writes (§14.1–§14.2, §14.4 clear). Live dispatch (§12.9) persists messages, receipts, contacts, push names, picture removal, clear, delete-for-me and chat summaries, and forwards the matching webhook names. History sync (§12.10) queues batches of 4, tracks progress and runs `EnrichContactPhones`. `ExtractChatThumbnail`, link previews and `NormalizeWithThumbnails` (§13.10, §13.12) fill stored and webhook previews. The media semaphore skips a preview when it is full. `make golden-ts` writes the §13.13 fixtures and the Go tests match them. `FindRawMessage` returns the envelope, `nil` when the id is missing, and 409 `AMBIGUOUS_MESSAGE_ID` when two rows match. `ReadConversation` and `SetReadState` (§14.3) move the marker, recount only later live inbound messages, and publish even when the marker does not move. `DeleteConversation` (§14.4) writes the receipt before the row goes away, so history and chat summaries cannot recreate it, then deletes the conversation prefix. An unknown storage name leaves `files_deleted_at` empty. Call offers, notices, accepts, rejects and terminates forward a Baileys `call` event. `RejectCalls` rejects the offer. `messageOnCall` sends through `Engine.Send` when the socket can send. Typing finds the private conversation by phone or LID (§12.11). Joined groups, group changes, blocklist changes and label edits are forwarded. `messages.media-update` decrypts with the stored media key. A missing row is 404 `Message not found`. The download waiter that persists a new direct path is still §12.13.

## Verified

- `make check` exited 0 on `d0363dd`: generate clean, lint 0 issues, `go test -race ./...` green, frontend 325 pass, 8 skip, 0 fail. A heartbeat or revoked-session close could arrive as EOF when the read context was canceled before the close frame. The socket now writes the close frame first.
- Engine tests with a fake client: connect, disconnect (close then connecting, 428), remote logout clears messages, locked logout keeps them, temporary ban deletes the device, stream replacement keeps it, the 7th QR and a QR timeout clear the code, a stale generation is ignored.
- Session routes: empty list, signature blank 400, non-admin `enabled:false` 403, non-admin `enabled` on update 403, admin missing session 404, API missing session 401 `Unknown session`, archive / un-archive / remove messages, send history week bucket `1-2025`, 20-session cap under 21 concurrent creates (exactly one 429).
- Cleanup of an unknown storage name returns 503 and leaves the row. Logout cleanup deletes messages and resets unread.
- `make check` exited 0 on the live-dispatch slice: generate clean, lint 0 issues, `go test -race ./...` green, frontend 325 pass, 8 skip, 0 fail.
- Host Go is the dnf package (`go1.27.4`). sqlc v1.31.1, golangci-lint v2.15.0 and govulncheck v1.10.0 are in `~/go/bin`.
- `go test -race ./internal/chat` and golangci-lint on that package passed for `FindRawMessage`, `ReadConversation` and `SetReadState`. A full `make check` was not re-run for that slice.
- `go test -race ./internal/chat/ ./internal/media/` and golangci-lint on those packages passed for conversation deletion receipts and local file cleanup. The retry worker is still M8.
- `go test -race ./internal/wa/` and golangci-lint on that package passed for call events. `messageOnCall` sends through `Engine.Send` when the client can send.
- `go test -race ./internal/wa/ -run TestPrivateConversationMatchesPhoneOrLID` passed. A chat with no messages does not count as typing.
- `go test -race ./internal/wa/ -run TestGroupBlocklistAndLabelForwards` and golangci-lint on `internal/wa` passed.
- `go test -race ./internal/wa/ -run TestMediaRetryForward` passed. The decrypted direct path is forwarded. A missing message is 404 `Message not found`. The download waiter is still §12.13.
- `make check` after the media-retry commit: generate clean, lint 0 issues, `go test -race ./...` green. Frontend: 324 pass, 8 skip, 1 fail (`audio-auto-download`, Chrome exit 139). That file passed alone. The test stays as written.
- The §14.11 store cases are covered: identity merge and conflict, field precedence, insert plus a new `clientRequestId`, edit, revoke, receipt order, reaction order, poll votes, final live location, clear, history resurrection, unread recount, read marker, deletion idempotency and storages.
- `go test -race ./internal/chat/ -run 'TestCursor|TestContactDTO|TestMediaDTO|TestMessageDTO|TestConversationDTO'` and golangci-lint on that package passed. A cursor from another filter is rejected. A deleted message clears its body. A contact display name skips blank fields.
- `go test -race ./internal/chat/ -run 'TestParseConversationQuery|TestListConversationsPages|TestConversationListUsesTheIndex'` and `./internal/httpapi/ -run TestListConversationsRoute` passed. The list keeps the activity order, skips groups and empty chats, and the 100k plan uses `wa_conversations_list_idx`.
- `go test -race ./internal/chat/ -run 'TestParseMessageQuery|TestListMessagesPages|TestMessagePageUsesTheIndex'` passed. History comes back oldest first. `before` and `after` cannot both be set. The 100k plan uses `wa_messages_conversation_order_idx`.
- `go test -race ./internal/chat/ -run TestGetConversationAndMessage` and `./internal/httpapi/ -run TestListConversationsRoute` passed. A private chat with no messages is returned. A group is not. A deleted message stays, with an empty body.
- `go test -race ./internal/chat/ -run 'TestParseMediaQuery|TestListMediaPages'` passed. Gallery is newest first and includes audio and documents. Other kinds are oldest first. A sticker stays out of the gallery. Count ignores the cursor.
- `go test -race ./internal/chat/ -run 'TestParseLabelQuickAndCreate|TestLabelsQuickMessagesAndCreate|TestRefreshAvatar'` and `./internal/httpapi/ -run TestChatWriteRoutes` passed. A duplicate label is the generic 409. A duplicate quick command names the command. Creating the same phone twice returns the existing chat. An avatar check younger than an hour skips WhatsApp.
- `go test -count=1 -run TestContract ./internal/chat/ ./internal/realtime/` passed, and `bun test --max-concurrency 1 ./test/contracts/contracts.test.ts` passed 57 files. Each golden is built by the DTO mappers or the realtime event shape, then parsed by the frontend zod schema.
- `make check` on `8165aea`: generate clean, lint 0 issues, `go test -race ./...` green. Frontend 381 pass, 8 skip, 1 fail (`test/chat/frontend-delete-browser.test.ts`, "Batch success kept selection"). `bun test --max-concurrency 1 ./test/chat/frontend-delete-browser.test.ts` then passed. The test stays as written.
- `make check` on `4621ec7`: generate clean, lint 0 issues, `go test -race ./...` green. Frontend 381 pass, 8 skip, 1 fail (`test/chat/contact-library-browser.test.ts`, 390px, `Inspector.targetCrashed`). `bun test --max-concurrency 1 ./test/chat/contact-library-browser.test.ts` then passed both viewports. The test stays as written.
- `make check` exited 0 on `9fb9255`: generate clean, lint 0 issues, `go test -race ./...` green, frontend 382 pass, 8 skip, 0 fail.

## TypeScript cases ported

- `lib/jid-creator.ts`, `lib/phone-number-formatter.ts`, `lib/chat-identity.ts` and `test/whatsapp/chat-identity-helpers.test.ts`.
- `lib/vcard.ts` and `test/whatsapp/vcard.test.ts`, except the cases that go through `normalizeWhatsappMessage`.
- `lib/whatsapp-event-normalizer.ts`, `lib/whatsapp-interactive.ts` and `lib/whatsapp-poll.ts` for the cases in `internal/wa/normalize/message_test.go` and `testdata/*.ts.json`. `lib/chat-thumbnail.ts` and `lib/chat-link-preview.ts` for the byte branch. `lib/vcard.ts` and `lib/webhook-message.ts` for those fixtures.
- `shared/whatsapp-format.ts` `hasWhatsAppLink` cases, `lib/chat-store.ts` and `lib/chat-identity.ts` `ensureChatContact` for identity merge, inserts, edits, revokes, reactions, polls, receipt status, unread, history resurrection, clear, contact batches and chat summaries. `findLegacyMessage`, `readConversation` and `setConversationReadState` for the raw lookup, the unread recount and the read/unread marker. `deleteConversation` for the receipt, the history block and local file cleanup.
- `lib/chat-history-sync.ts`, `lib/chat-contact-enrichment.ts`, and the live `messages.upsert` / receipt / contact / chat-summary path in `lib/whatsapp-session.ts`. `onCall` maps the whatsmeow call events and rejects when configured. The text reply goes through `Engine.Send`. `publishReceivedTyping` matches the conversation by phone or LID. `messages.media-update` is the decrypted direct path, or 404 `Message not found` when the row is missing.
- `modules/sessions/*`, `services/whatsapp.ts` create/update/load/connect/archive/un-archive/remove/logout, `lib/session-deletion.ts`, `modules/send-message-history`.
- Lifecycle cases from §12.7 and §12.17 with a fake client. No personal WhatsApp number is paired.

## Pending

- M4 manual: a session card in the UI shows connected, with Desconectar. Restart, logout from the phone, QR expiry and session delete are still unchecked. Do not use a personal number.
- M5 manual, after a restart of `zappaz serve`: with `syncFullHistory` on a test account, history imports conversations and messages without marking them unread, reports progress and completes once. Messages, edits, deletes, reactions and receipts from the phone show up in the database within a second. Newsletters, peer messages and ignored groups stay out of the database. The connected session stays idle until that restart.
- M6 code is done: cursors, DTOs, conversation and message reads, media, labels, quick messages, create/read/delete, avatar refresh, library, saved contacts, the API message query, and §26.4 layers 1 and 2. Go compares `internal/chat/testdata/contracts` and `internal/realtime/testdata/contracts`. `web/test/contracts/contracts.test.ts` parses each file. `go test ./internal/chat ./internal/realtime -update` rewrites them. Layer 3 HTTP captures stay with OpenAPI in M11. Writes publish after commit: create, read, read-state, delete, labels, quick messages, avatar, and saved-contact save/update/unsave. Reads do not publish. Sending is M7. `messageOnCall` sends through `Engine.Send`. The dev database picks up the list index from `00002` on the next process start. Manual: list, scroll, search, unread, labels, quick messages, contacts, and two live tabs. Do not restart the running `make dev` for this.
- M7 code is in: `Engine.Send` (§15), chat composer and API send/edit/delete routes (§19.4), `messageOnCall` through that send, link preview on text, and `SetMediaHTTPClient(outbound.MediaHTTPClient())` in the client opener. A send failure log keeps session, type and error. The recipient JID is not logged. `Geocode` returns the error; the location sender logs `Error fetching location from address` without the address. There is no `app.New`; the opener calls `MediaHTTPClient()`, and `New(Options{})` plus `MediaHTTPClient()` already refuse `127.0.0.1`. `make check` on `4621ec7` passed generate, lint and the race suite. The only failure was a Chrome crash in `contact-library-browser`, and that file passed alone. Manual send of each type stays human. Do not send from the connected session.
- M8 code is done. `GET …/conversations/{conversationId}/media/{mediaId}/content` and `GET …/message/{messageId}/media/binary` and `…/base64` use rate, session and session auth. A stored file is served when the session status is not `open`. Groups are 404 on the chat route and allowed on the API routes. The limits route returns `maxFileSizeBytes` and `maxFileSizeMb`. `CleanupPendingReceipts` and `ReconcileOrphans` exist. Their startup and timer loops are the §22 jobs in M11, so `serve` does not start them. `make check` exited 0 on `9fb9255`: generate clean, lint 0 issues, `go test -race ./...` green, frontend 382 pass, 8 skip, 0 fail. Manual: persistence off and on, image, video seek, voice note, document, and deleting a conversation removes its files. Do not restart the running `make dev`. Do not send from the connected session.
- Profile-picture refresh on connect is M10.
- Manual dashboard pass can run against the `make dev` process that was restarted after the live-dispatch build. It is listening on `:3001`.
- `docker/Dockerfile` is M11.

## Open questions

None. Frontend tests stay serial (`bun test --max-concurrency 1`) because Chrome 158 dropped a selection click in `frontend-delete-browser` once while the race detector was also running. The same file passed alone.

## Manual steps for a human

- Restart `zappaz serve` when you want the new session routes. Log in, confirm one WebSocket per tab, edit the profile, change the password and watch the other tab lose the session (about 15s), create/list/revoke API keys, manage users.
- Pairing: start a session, scan the QR with a test phone. The server must not log the QR text or the device JID.
- The connected session stays idle. Nothing is sent to it. Restart `zappaz serve` before a live message or a history batch can hit this build. The process that is already running does not have it.
