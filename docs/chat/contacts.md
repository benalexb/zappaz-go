# Chat contacts

[← Chat](README.md)

## Address book and identity

The address book is local and belongs to the session, separate from [conversations](conversations.md). Receiving messages or syncing contacts creates only internal identities (`isSaved: false`); saving to the address book is always an explicit action. No contact operation changes the address book or the chat in WhatsApp.

`ContactDTO` includes `isSaved: boolean`, `localName: string | null`, `email: string | null`, `annotations: string | null` and `lid: string | null`, separate from `phoneNumber`. `displayName` uses `localName` first, then the WhatsApp name or push name, the phone number and the JID. Sync does not change the local fields.

A phone number (PN) and a LID that the payload links explicitly resolve to the same contact and conversation in the session, and known UUIDs and identifiers are kept when a partial event leaves them out. A phone number is never inferred from a LID, and nothing is matched by name. When a send finds that WhatsApp knows a contact by [another form of its number](../api.md#recipients-without-whatsapp), the contact takes that number, also a saved one. Contradictory links, or separate histories, produce `CONTACT_IDENTITY_CONFLICT`; see [sync diagnostics](realtime.md#diagnosing-sync-failures).

## Profile pictures

`avatarUrl` is an external WhatsApp URL; no local files are created. The `wa_contacts.avatar_checked_at` column records the last successful lookup. It is returned as `avatarCheckedAt`, an ISO string or `null`, in the contact nested in the conversations GET and in every other `ContactDTO`. The cache lasts one hour. It does not use `updatedAt`, because other changes to the contact must not extend it.

The card uses IntersectionObserver. Only when it enters the visible area of the list does the interface check the date it already has, without asking the server whether the cache is still valid. An empty date, or one an hour old or more, triggers `POST /api/v1/session/:sessionId/contacts/:contactId/avatar`, with no body. The server requires access to the session and a contact linked to a private conversation with messages, checks the cache itself, and shares simultaneous lookups of the same session and contact within the process. It returns `{status:'success',data:ContactDTO}`. The result updates the local cache, and the WebSocket sends the contact and its revision after the commit. An unchanged URL still renews the date. A contact with no picture, or with a hidden one, is a successful lookup too: the route returns 200 with `avatarUrl: null`, clears the stored URL and stores the date, so the cache applies.

Temporary errors return 503 `PROFILE_PICTURE_UNAVAILABLE` without clearing the URL or changing `avatarCheckedAt`. The interface keeps the picture or the initials, does not retry in a loop, and tries again when the card comes back into view. A disconnected or disabled session returns 409 when the cache has expired; a fresh cache can be served without a WhatsApp connection. Contacts of another session, or without a private conversation with messages, return 404. There is no polling and no sweep over all contacts on connect, on sync, on contact events or in the hourly task. A picture event with `imgUrl: "changed"` triggers no lookup; `"removed"` clears the stored URL. Internal identities without messages stay stored, but cause no picture lookups and do not become address book entries.

Interface regression test, in `web/`: `bun test --max-concurrency 1 ./test/chat/avatar-browser.test.ts`. The browser test uses React in headless Chrome and a simulated IntersectionObserver, and is skipped without `google-chrome`. The server regression test is `go test -count=1 ./internal/chat/ ./internal/wa/ -run 'TestRefreshAvatar|TestContactPicture'`.

## Endpoints

Base: `/api/v1/session/:sessionId`.

| Method and route | Contract |
| --- | --- |
| `GET /contacts` | Lists saved contacts only, with search `q` and cursor pagination. The local name is part of the search and the ordering. |
| `POST /contacts` | `{name,phoneNumber,email?,annotations?}`; creates a contact (201), reusing an existing identity and conversation. It creates no conversation and sends no message. A phone number already saved in the session returns 409 `CONTACT_PHONE_TAKEN`. |
| `PUT /contacts/:contactId` | `{name,email?,annotations?}`; saves an internal identity to the address book, even one with only a LID. |
| `PATCH /contacts/:contactId` | `{name,email?,annotations?}`; edits the local data of a saved contact. The phone number cannot be edited, because it identifies the history. |
| `DELETE /contacts/:contactId` | Sets `isSaved: false` and clears `localName`, `email` and `annotations`; keeps the identity, conversation, messages and media. |

The name is required, up to 200 characters. The email is optional, must be valid and has up to 254 characters; annotations are optional, up to 5,000 characters. Values are trimmed. `""` or `null` clears an optional field, and leaving a field out of a PATCH or PUT keeps its value. The phone number must include the country and area codes; spaces, `+`, parentheses and hyphens are removed.

Mutations return `{status:'success',data:ContactDTO}`. New messages do not bring a removed contact back to the address book. Deleting a conversation keeps the address book too.

## Pagination

`limit` accepts 1–100 (default 50) and `q` up to 200 characters. Example:

```text
GET /api/v1/session/SESSION_ID/contacts?limit=50&q=Maria
GET /api/v1/session/SESSION_ID/contacts?limit=50&q=Maria&cursor=ENCODED_CURSOR
```

```json
{"status":"success","data":[],"page":{"nextCursor":null,"hasMore":false}}
```

While `hasMore=true`, send `nextCursor` with the same filters and session. Cursors are opaque and signed: do not use IDs, build them yourself or reuse them across scopes. URL-encode the cursor.

The contact and conversation searches show what you type at once, but apply the local filter and the request after 500 ms without changes. The `web/src/hooks/use-debounce.ts` hook cancels the timer on unmount, and the filter sync restarts for each session. The multiselect reuses this hook.

## Interface

The side list has no tabs. The new conversation button (**Nova conversa**) opens the address book; the back button returns to the list and gives focus back to the first button. The session picker stays on both screens, and the searches and the unread filter survive switching between them. Opening a contact selects its conversation and returns to the list.

Clicking the avatar or name in the header opens `contact-details-panel.tsx`, with the picture, name, phone number, email and local annotations. On wide screens it appears on the right; on smaller ones it takes over the conversation area without unmounting the history. The pencil opens `contact-form.tsx` in the panel itself; back, cancel or save returns to the details. The forms use the same `PhoneInput` as `/account`.

Unsaved identities offer to save the contact (**Salvar contato**), even with only a LID. The menus in the contact list offer delete, but not edit. The edit and save actions in the conversation list open the panel too. Changing the session or conversation, or losing access, discards the panel and the media selection. The panel's previews are described in [media](media.md#gallery-and-contact-panel).

Shared contact cards look the phone number up in the address book, whatever the search or page of the sidebar. Saved contacts show only the **Send message** action; the others also show the save action, which disappears after saving. The phone numbers in a vCard do not link the sender's PN and LID; see [messages](messages.md#normalized-content).

## Realtime

Changes publish `chat.contact.upserted` and update the linked conversations through `chat.conversation.upserted`. Subscription and reconciliation are in [realtime](realtime.md).
