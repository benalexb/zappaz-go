# Chat realtime and sync

[← Chat](README.md)

## Connection and cache

Each tab uses the shared WebSocket at `/api/ws`, with an HttpOnly cookie; integrations use a global or session API key. Transport, authorization and invalidations are in [application realtime](../realtime.md).

Selecting a real session turns on REST (`web/src/services/chat.ts`) and the single set of listeners in `realtimeChatEffectAtom`. `chat.session.subscribe` and `chat.session.unsubscribe` keep only the selected session. The initial load waits for the acknowledgement; a reconnection subscribes again and refetches the snapshots and pages already loaded. The cache merges HTTP and events by ID and revision. Events have no durable replay; HTTP reconciles the data.

When the notice capacity is exceeded, or when the server can check access again after a database failure, the shared `app.resync` control asks for a new reconciliation even with the socket connected. The chat refetches every page already loaded and then drops the old event overlay, so records missing from the snapshot do not come back; removed conversations do not leave an invalid selection. Live messages stay visible until the snapshot has loaded. If the conversation list or the open conversation fails with a temporary error, or the server refuses the subscription, the chat keeps what it shows and asks again for only that, every 10 seconds. A reload that is cut off, for example by loading older messages, runs again. Profile pictures and group members are not requested again. Drafts and pending optimistic sends are not deleted by a temporary overload or a database failure. Repeated signals during a query are merged, with no message queue and no constant canceling and restarting of the snapshot. Admission, signal and retry details are in [application realtime](../realtime.md#input-limits).

Contact, conversation, message, media and sync events update the cache directly. Each stored change is read from the database once, in the order of the changes, and sent to every subscribed tab that still has access in this order: contact, message, media, conversation. The data has the same shape as the HTTP responses. Messages of conversations that the interface does not show, such as broadcast lists, are not sent. If 256 changes of the session wait, or one waits for more than 5 seconds, the server keeps only the newest and sends `app.resync`, so that the tabs reload. A burst of events refreshes the media, documents, links and saved contacts at most once per second. `chat.session.revoked` removes access to the session's chat without disconnecting other resources. The server sends it only when the access is really gone: the session was deleted, the credentials were rejected, or the user or key may not see the session. If the check itself or the reading of a change fails, or takes more than 5 seconds, the subscription stays and events are withheld until a check works again. `app.resync` follows the next periodic check that works, up to about 16 seconds later. The [translations](translation.md#realtime) go only to the tabs of the person who asked for them. The specific rules are in [contacts](contacts.md#realtime), [conversations](conversations.md#realtime) and [labels](labels.md#realtime-and-isolation).

The chat has no status footer. A compact indicator stays in the picker. Sonner toasts with `richColors` report the WebSocket and WhatsApp connections, sync and failed queries, with separate IDs per session. Actions to reconnect, reload the history, open the session or log in again appear when they apply. Reloading queries the stored data; it does not force a WhatsApp sync. Notices disappear when you change the session or leave, and none are created without a session.

## Incoming typing indicator

The server turns a `composing` presence update into `chat.typing`, in the chat's standard envelope, with `data: { conversationId }`. Only existing private conversations with stored messages count; PN and LID use the session's identity. Your own events and group events are ignored. Delivery needs a subscription and authorization in the session, whatever the webhook configuration.

When you open a private conversation, the interface sends `chat.presence.subscribe` with `{ sessionId, conversationId }` over the shared WebSocket, after the session subscription and with WhatsApp connected. The server checks access to the session, looks up the private conversation's JID in it and calls whatsmeow's `SubscribePresence`; the response is `{ ok: boolean }`. The subscription is renewed when the WebSocket or WhatsApp reconnects, if the conversation is still open. Chats are not all subscribed automatically. whatsmeow offers no way to cancel this subscription: after you close or change the conversation, Zappaz makes no new requests for the previous one, but WhatsApp may keep sending its events. Events received still follow the normal webhook settings.

The interface shows a bubble with three waving dots at the end of the conversation's history. Each event renews the 5-second deadline. A new message received live removes the indicator; history, receipts and sent messages do not. Presence is not stored, and is cleared when you disconnect, lose access, delete the conversation, or change or leave the session. The animation respects reduced motion and does not force scrolling for someone reading earlier messages.

Typing in Zappaz's composer sends no presence. There is no indicator in the header or in the conversation list.

## History sync

`syncFullHistory` is `false` by default. You turn it on with **Sync history** in the session's settings, best before you pair the device: a change applies at once, but does not make WhatsApp send the history again. Batches that are still waiting when you turn it off are not imported, and turning it on again does not bring them back. The connection keeps the Chrome profile even with full history, because the macOS Desktop profile failed to generate the QR code and entered a reconnection loop in real use. There is no button to force a full resync.

The server downloads and imports the batches of a session one after another, whatever page is open. A persistent toast follows the import: saving, waiting for more data, done or failed, with the number of messages processed, reprocessed ones included. `chat.session.state` delivers the progress. Reopening restores the current state without announcing an old completion.

Imported messages (`source: "history"`) are not added to an open conversation one by one: the interface refetches the loaded pages, at most once per second. A message older than those pages appears when you scroll up to it.

Pending batches are stored. A new connection does not interrupt the import, and after a restart it goes on where it stopped as soon as the session is connected. The counters live in the process and start from zero then. The end of the login, such as a logout, deletes the pending batches. A logout also deletes the stored messages and media; a lock or a ban keeps them. Failures keep the data and appear in the chat. Synced contacts do not join the address book automatically, and conversations without messages do not enter the list, as described in [visibility](conversations.md#model-and-visibility).

## Diagnosing sync failures

`CONTACT_IDENTITY_CONFLICT` rejects only the conflicting item: the contact, chat summary and message steps go on, and the history moves through the rest of the batch. Existing links and history are kept, and each message checks its identity. A rejected item publishes no success.

A batch with rejections logs the warning `WhatsApp batch processed with identity conflicts`, with the `sessionId`. Progress counts items processed without a conflict, which are not necessarily new records: duplicates and ignored items can count too.

A sync with rejections continues with the other items and batches, stays in `saving` while it works, and ends in `error` to show a partial result. The log then has one line for the batch, with the number of items that were not stored and the first reason. A download that fails, or a database that is unavailable for a moment, is tried again for about 10 minutes, with the warning `history sync batch failed; trying again`. The import stays in `saving` meanwhile, and the batches behind it wait. When that does not help, or the file is gone or damaged, the batch is given up with the error `history sync batch failed`. The others go on, and the sync ends in `error`.

A failed media download logs one `debug` line with the session and message. `MEDIA_UNAVAILABLE` means the download returned no bytes here; it does not prove that the file expired in WhatsApp.

## Acknowledging sync failures

After an import failure, `chat.session.state.data.syncProgress.errorId` identifies the current error. Closing the notice, or choosing **Reload history**, sends `chat.sync.acknowledge` with `{ sessionId, errorId }`, and the response is `{ ok: boolean }`. The socket must be subscribed and authorized in the session.

The acknowledgement clears only the matching failure in the server's memory and publishes the updated state to clients, without deleting data or restarting the import. A later failure gets another ID, and old acknowledgements do not remove it. If there is pending work, the sync continues. Reloading the history also refetches the conversation and message queries that are active in the interface.
