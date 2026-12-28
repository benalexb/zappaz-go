# Progress

Updated: 2026-12-05

M0 to M11 are done. M12 is done except its §28 box, which waits on one manual check (issue #6). Each milestone below names its closing commit and its last recorded check. The repository history starts at `09670aa`, the first M8 commit, which already holds M0 to M7, so their closing commits are not in this history. Commit hashes in older records that are not in `git log` come from before that point. What is still open is under "Known gaps".

## Milestones

### M0: Bootstrap

Module, config, logging, jsutil, clock, apperr, validate, `zappaz version` and `healthcheck`, the architecture test, CI and the Makefile. Closing commit: before `09670aa`. Check: not recorded on its own. Every later `make check` runs these tests.

### M1: Database

`00001_init.sql` with goose up and down, the pool, `InTx`, error mapping, advisory-lock keys, `zappaz migrate` (goose, then whatsmeow), `testdb.New` and the fixture builders. Closing commit: before `09670aa`. Check: not recorded on its own.

### M2: HTTP platform and authentication

The §8 platform and §9 authentication. `zappaz serve` listens, migrates, bootstraps the admin and stops on SIGTERM. `zappaz create-admin` inserts an administrator. Closing commit: before `09670aa`. Check: not recorded on its own.

### M3: Events, realtime and the frontend

Event bus, native WebSocket and the React app. Closing commit: before `09670aa`. Check: `make check` exited 0 on `d0363dd`, frontend 325 pass, 8 skip, 0 fail.

### M4: WhatsApp engine and sessions

Engine lifecycle, QR, JID helpers and session routes (§12.1 to §12.7, §12.11, §12.14, §12.16, §14.10, §19.2). Closing commit: before `09670aa`. Check: not recorded on its own. The engine tests run with a fake client.

### M5: Normalization and ingestion

Versioned `raw_content`, content unwrap, vCards, `Normalize`, chat-store writes, live dispatch, history sync with `EnrichContactPhones`, thumbnails and link previews, calls, group, blocklist and label forwards, and `messages.media-update`. Closing commit: before `09670aa`. Check: `make check` exited 0 on the live-dispatch slice, frontend 325 pass, 8 skip, 0 fail.

### M6: Chat UI backend

Cursors, DTOs, conversation and message reads, media lists, labels, quick messages, create, read and delete, avatar refresh, the library, saved contacts, the API message query, and §26.4 contract layers 1 and 2. Closing commit: before `09670aa`. Check: `make check` on `8165aea` passed generate, lint and `go test -race`. The frontend had one Chrome failure in `frontend-delete-browser`, and that file passed alone.

### M7: Sending

`Engine.Send`, the chat composer, the API send, edit and delete routes, link previews and the SSRF client. Closing commit: before `09670aa`. Check: `make check` on `4621ec7` passed generate, lint and `go test -race`. The frontend had one Chrome crash in `contact-library-browser`, and that file passed alone.

### M8: Media

Range serving, retrieval with one download per object, fs and S3 storage, orphan reconciliation, pending cleanups and the media routes. Closing commit: `84b9db3`. Check: `make check` exited 0 on `9fb9255`, frontend 382 pass, 8 skip, 0 fail.

### M9: Webhooks

The 26 events, header and secret rules, payload goldens, quotas, session and global routes, and the per-destination dispatcher. Closing commit: `7199e94`. Check: `make check` on `c2e6f0d` passed generate, lint and `go test -race`. The frontend had one Chrome crash in `audio-waveform`, and that file passed alone.

### M10: WhatsApp actions and MCP

Group, profile, privacy and block actions, the action routes, the MCP backend and route, and the on-connect picture refresh. Closing commit: `84ee278`. Check: `make check` exited 0 on `ce3e8d2`, frontend 382 pass, 8 skip, 0 fail.

### M11: OpenAPI, jobs, Docker and documentation

The generated OpenAPI document, `/docs` behind sign-in, the hourly and minute jobs, the production image and its CI job, and the pt-BR product docs. Closing commit: `0d7934a`. Check: `make check` exited 0 on `c4c0510`, frontend 382 pass, 8 skip, 0 fail. The local image was 69,592,625 bytes compressed and the CI-built one 71,664,879 bytes. The compose smoke test returned `{"ok":true}`.

### M12: Parity and hardening

Closing commit: PR #12, which closes issue #7. Before it: `595d780` reconnects a session whose saved status is `open`, PR #9 decrypts live poll votes (#2), PR #8 connects again after a terminal close (#3), PR #10 makes CI green (#4), and PR #11 embeds the web build gzipped (#5).

- §26.6: the owner's run on 2026-12-04 is recorded in `docs/DECISIONS.md`, "manual run of §26.6".
- §1.3 targets: unpaired cold start answered `/health` in 0.062 s at 72,540 KiB RSS. Idle RSS with one open session was 37,280 KiB. The stripped binary is 38,424,736 bytes with the web build embedded gzipped (PR #11), under the 40 MB target. It was 44,597,408 bytes before. `make size` and the CI `docker` job fail at 40,000,000 bytes or more. The image is under 160 MB. A browser pass against that binary signed in, opened a deep link, ran the service worker, rendered a PDF and showed the PWA update prompt.
- §28 (issue #6, PR #13; stored group messages added in PR #53): 48 of 49 items are ticked, each with its tests or recorded evidence. The new tests in PR #13 found five bugs, now fixed: the realtime hub closed sockets on shutdown without 1001, a streamed JSON body could pass the cap and be decoded, the PWA manifest was served as `text/plain`, `serve` closed realtime sockets after the engine instead of right after HTTP, and the `messages.reaction` sender came from the target key instead of the reacting message. The last item, the history-sync toast, needs one look on a test session.
- `govulncheck ./...` found nothing on `0d7934a`. `go test -race -count=3 ./...` exited 0 in 52 s.
- Load (`-tags load`): one session reached 859.37/s on the owner's machine, which is the per-session ceiling. Four sessions on one engine reached 1,047.99/s in total, p99 3.62 ms, with flat goroutines and heap. See `docs/DECISIONS.md`, "load target is per process".
- `TestWhatsApp` (`-tags whatsapp`) pairs a fresh session, exchanges a message and a poll vote with a second account, and logs out. It has not been run against a phone yet.
- Check: `make check` exited 0 on PR #12. Generate was clean, lint reported 0 issues, `go test -race ./...` passed, and the frontend was 382 pass, 8 skip, 0 fail.

### After M12: stored group messages

Issue [#51](https://github.com/benalexb/zappaz-go/issues/51): `GET /api/v1/session/{sessionId}/group/{jid}/messages` and the MCP tool `list_group_messages`, ported from the fork `benalexb/zappaz-lite@3eaffca`, which is now the pinned reference.

### After M12: configurable session limit

Issue [#52](https://github.com/benalexb/zappaz-go/issues/52): `SESSION_QUOTA_PER_USER`, default 20, as in the same fork. The web app now shows more than 100 sessions.

### After M12: groups and mentions in the web app

Issue [#85](https://github.com/benalexb/zappaz-go/issues/85): the chat shows groups, `@` opens the list of members, and messages show the names of the people they mention.

## Known gaps

- [#6](https://github.com/benalexb/zappaz-go/issues/6): §28 is 48 of 49. The history-sync toast still needs one look on a test session. Then tick that item and the M12 §28 box.
- [#2](https://github.com/benalexb/zappaz-go/issues/2): live poll votes are fixed in code (PR #9) but not checked on a phone. `TestWhatsApp` is that check.
- [#3](https://github.com/benalexb/zappaz-go/issues/3): reconnect after a 440 is fixed in code (PR #8) but not checked live.
- §26.6 step 7: logout from both sides and delete, on a throwaway session.
- A live edit setting `edited_at`.
- Older messages from the phone (§12.10) are not checked on a phone: a private chat that came with a LID, a group with more than 50 notices in a row, the end of the history, an attachment from an old message, and our own old attachment in a group.
- The manual parts of the §27 boxes for M3, M4, M5, M6, M8 and M10 are partial. Each box says what is recorded and what is not.

## Manual steps for a human

Use test accounts only. The agent does not send from the connected session.

- `TestWhatsApp`: `ZAPPAZ_TEST_DATABASE_URL=… ZAPPAZ_WA_PEER=… go test -tags whatsapp -run TestWhatsApp -v -timeout 10m ./internal/wa`. Scan the QR it prints, then reply to its message and vote on its poll from the peer phone.
- Step 7, on a separate session paired to the same test phone as an extra linked device, so the main session keeps its history. Log out from the phone: expect `LoggedOut`, status `close`, one `connection.update` webhook with `close` and 401, messages cleared (§12.7), and the `whatsmeow_device` row for that JID gone. Pair again and log out from the app, then check the same things. Delete the session from the UI: the row and the media prefix in the configured storage are gone.
- Edit a message on the phone and one from the chat UI. Each should set `edited_at`, change the stored text and forward one `messages.update`. If not, open a bug with the raw envelope (`FindRawMessage`).
- Issue #84: in a group, send a message that mentions a member (`@number` in the text and `mentions`), and a reply that does the same. Edit both through the API without `mentions`. On another member's phone, the mention must still be a link, and the reply must still show its quote.
- Issue #108: tap a click-to-WhatsApp ad that points at a linked test number, and write to it. The `inbound-message.upsert` webhook must have `ad.sourceId` equal to the ID of the ad in Ads Manager, and `GET …/messages` must return the same `ad`.
- Issue #3: trigger a 440 on a test session. Copy the database, run a second `zappaz serve` against the copy (it holds the same device keys), wait for the first instance to show the session closed, then stop the second one. Press "Connect" in the first instance's UI. The session must go to `connecting` and back to `open` without a QR. `TestConnectAfterTerminalClose` covers the same path with fakes.

- Issue #6: on a test session with `syncFullHistory` on, pair or reconnect so a history sync runs. The chat must show "Syncing history…" with the message count, then "The history provided by WhatsApp is synced". `web/test/chat/status-toasts-browser.test.ts` already drives these toasts in Chrome with fake state. Record the date and what you saw in the §28 item, tick it, and tick the M12 §28 box.

Record each result in `docs/DECISIONS.md`.

## TypeScript cases ported

- `lib/jid-creator.ts`, `lib/phone-number-formatter.ts`, `lib/chat-identity.ts` and `test/whatsapp/chat-identity-helpers.test.ts`.
- `lib/vcard.ts` and `test/whatsapp/vcard.test.ts`, except the cases that go through `normalizeWhatsappMessage`.
- `lib/whatsapp-event-normalizer.ts`, `lib/whatsapp-interactive.ts` and `lib/whatsapp-poll.ts` for the cases in `internal/wa/normalize/message_test.go` and `testdata/*.ts.json`. `lib/chat-thumbnail.ts` and `lib/chat-link-preview.ts` for the byte branch. `lib/vcard.ts` and `lib/webhook-message.ts` for those fixtures.
- `shared/whatsapp-format.ts` `hasWhatsAppLink` cases, `lib/chat-store.ts` and `lib/chat-identity.ts` `ensureChatContact` for identity merge, inserts, edits, revokes, reactions, polls, receipt status, unread, history resurrection, clear, contact batches and chat summaries. `findLegacyMessage`, `readConversation` and `setConversationReadState` for the raw lookup, the unread recount and the read/unread marker. `deleteConversation` for the receipt, the history block and local file cleanup.
- `lib/chat-history-sync.ts`, `lib/chat-contact-enrichment.ts`, and the live `messages.upsert` / receipt / contact / chat-summary path in `lib/whatsapp-session.ts`. `onCall` maps the whatsmeow call events and rejects when configured. The text reply goes through `Engine.Send`. `publishReceivedTyping` matches the conversation by phone or LID. `messages.media-update` is the decrypted direct path, or 404 `Message not found` when the row is missing.
- `modules/sessions/*`, `services/whatsapp.ts` create/update/load/connect/archive/un-archive/remove/logout, `lib/session-deletion.ts`, `modules/send-message-history`.
- Lifecycle cases from §12.7 and §12.17 with a fake client. No personal WhatsApp number is paired.
