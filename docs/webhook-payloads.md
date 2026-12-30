# WhatsApp webhook payloads

The examples are also in the webhook payloads section of the interactive reference at `/docs` (authenticated access), including full envelopes for message replies (`replyTo`), statuses, reactions and receipts.

Message events use the API's own contract, without internal whatsmeow structures. The formats below are stable.

## Received and sent messages

`inbound-message.upsert`, `outbound-message.upsert` and `messages.send` use the same content:

```json
{
  "event": "inbound-message.upsert",
  "payload": {
    "message": {
      "id": "00000000-0000-4000-8000-000000000001",
      "messageId": "ABC123",
      "conversationId": "00000000-0000-4000-8000-000000000002",
      "chatId": "5511999999999@s.whatsapp.net",
      "remoteJid": "5511999999999@s.whatsapp.net",
      "lid": "123456789012345@lid",
      "fromMe": false,
      "isGroup": false,
      "sender": {
        "id": "5511999999999@s.whatsapp.net",
        "name": "Maria"
      },
      "timestamp": "2026-10-30T23:20:00.000Z",
      "type": "text",
      "text": "Hello!"
    }
  },
  "session": {
    "id": "session-123",
    "status": "open",
    "jid": "5511888888888@s.whatsapp.net"
  }
}
```

- `timestamp`: ISO 8601 UTC, or `null` when missing or invalid.
- `id`: internal UUID of the stored message; `conversationId`: internal UUID of the conversation. Always present, but `null` when the event does not create a record (for example, a reaction or a control envelope). They come from the confirmed storage result, without another query. They are not the WhatsApp ID.
- `messageId`: WhatsApp ID of the message; `null` when unavailable. In `replyTo`, updates, reactions and receipts, the `id` fields are WhatsApp IDs. The content is normalized and is not a copy of the REST DTO.
- `chatId`, `sender.id`: `null` when unavailable. JIDs are kept whole; an `@lid` **is not a phone number**. In groups, `chatId` identifies the group and `sender.id` identifies the participant. In your own messages, the sender is the session's JID, when known.
- `sender.name`: the display name received, when available.
- `remoteJid` and `lid`: always present, each with a fixed meaning. `remoteJid` holds only the phone number JID (`@s.whatsapp.net`); `lid` holds only the `@lid` JID. Normalization combines the chat's main and alternative JIDs and never swaps the two fields according to the addressing mode. It removes device suffixes from these two references, and from `sender.id`. `chatId` and `sender.id` keep the received addressing mode.
- When a message carries only one of the two, the server looks for the other in whatsmeow's own LID mapping (the phone number for received and sent messages, and the LID for sent ones). An identifier that is still unknown stays `null`; the server never derives a phone number from the LID itself. In groups, broadcasts and other non-private chats, both are `null`: use `chatId` for the chat and `sender.id` for the participant.
- `type`: `text`, `image`, `video`, `audio`, `document`, `sticker`, `location`, `contact`, `reaction`, `poll`, `album`, `group_invite`, `system`, `unavailable` or `unknown`. Unsupported types do not expose raw content.
- `status`: optional; `error`, `pending`, `sent`, `delivered`, `read` or `played`. It is not inferred when missing.
- `text`: the text, or the media caption, when available.
- `replyTo`: reference and normalized content of the quoted message, when whatsmeow provides it. Example: `{ "id": "original-message", "senderId": "optional-jid", "type": "text", "text": "Can we meet tomorrow?" }`. For media, it includes `type`, the caption in `text`, metadata in `media`, and `media.thumbnail` when there is a valid JPEG; locations, contacts and reactions use the same fields as the main message. It has no `downloadPath`, because the quoted message may not be stored. Normalization goes one level deep, without a nested `replyTo`, raw `contextInfo`, base64 of the full file or media keys. If the event does not carry the quoted content, only the reference is kept, with `type` as an empty string (the database is not queried).
- `mentions`: optional list of the mentioned JIDs.
- `ad`: the [click-to-WhatsApp ad](#click-to-whatsapp-ads) that the message came from. Left out for every other message.
- `location`: `{ "latitude": -23.5, "longitude": -46.6, "name": "Optional name", "address": "Optional address", "url": "www.google.com" }`. Every field is optional. `"ended": true` marks the last position of a live location that is over. `locationMessage` and `liveLocationMessage` keep the available data even without coordinates; a missing latitude or longitude is omitted, never inferred as `0,0`. The URL is kept as received and may have no protocol; validate it before you create links.
- `contacts`: list of `{ "name": "Name", "vcard": "original vCard", "parsed": { ... } }`. The three fields are always present in each contact and are `null` when missing or unreadable. The original is kept and the extracted data is sent with it; `parsed` is `null` when the content cannot be read.
- `reaction`: `{ "messageId": "target-message", "emoji": "👍" }`. An empty emoji means removal.

| Normalized type | Own fields | Notes |
| --- | --- | --- |
| `text` | `text`, `interactive`, `selection`, `templateReply` | The interactive fields appear only when provided. |
| `image`, `video`, `audio`, `document`, `sticker` | `media`, `text` | The caption and the media metadata are optional. |
| `location`, `contact`, `reaction` | `location`, `contacts`, `reaction` | Each field belongs to the matching type. |
| `poll` | `poll` | Question, options and votes received. |
| `album`, `group_invite` | `album`, `groupInvite` | A media group or a group invite. |
| `system`, `unavailable`, `unknown` | `system`, `unavailable` | Notices, and content that is unavailable or not recognized. |

Ephemeral messages, view-once messages and documents with captions are unwrapped into the same contract. These events never include cryptographic keys, raw `contextInfo` or base64 of the full file. The JPEG thumbnail is the exception: when WhatsApp provides one and it is valid, it appears in `media.thumbnail` and/or `replyTo.media.thumbnail` as `{ "mimeType": "image/jpeg", "base64": "...", "width": 80, "height": 60 }`. Previews that are missing, invalid or larger than 256 KiB are omitted. Nothing is downloaded to generate thumbnails. This applies to `inbound-message.upsert`, `outbound-message.upsert` and `messages.send`, in session and global webhooks, and in session logs and retries.

### Click-to-WhatsApp ads

When a customer taps a Meta ad that opens WhatsApp and writes, WhatsApp adds the details of the ad to that message. They are in `ad`, for every `type` of message except `unknown`, whose content the server does not read:

```json
{
  "type": "text",
  "text": "Hello! Can I get more info on this?",
  "ad": {
    "sourceType": "ad",
    "sourceId": "120210000000000000",
    "sourceUrl": "https://fb.me/example",
    "sourceApp": "facebook",
    "title": "Two-bedroom apartment",
    "body": "Near the park. Write to us!",
    "ctwaClid": "example-click-id"
  }
}
```

- `ad` is present only when WhatsApp marks the source as an ad (`sourceType` is `ad`) or sends a click ID (`ctwaClid`). Previews that are not ads are left out.
- All seven fields are always there, each a string or `null`. `sourceId` is the ID of the ad, or of the post when `sourceType` is `post`.
- `title` and `body` are cut at 1,024 characters. The other values are `null` when they are too long (2,048 characters for `sourceUrl`, 1,024 for the rest), because a part of an ID or of a link is wrong.
- The values come with the message and the server does not check them with Meta. A modified app can send any of them, so validate `sourceUrl` before you create links.
- The image of the ad is not included.

The stored message keeps `ad`, also after an edit, and the [message DTO](chat/messages.md#normalized-content) has it. Messages stored before this field existed do not get it.

### Shared contacts (vCard)

`contactMessage` (one contact) and `contactsArrayMessage` (a list) are normalized as `type: "contact"` and `contacts: [...]`. Each item keeps the exact `vcard`, without correcting or replacing its content, together with the parsed data:

```json
{
  "name": "Zappaz Test Contact",
  "vcard": "BEGIN:VCARD\nVERSION:3.0\nN:Test Contact;Zappaz;;;\nFN:undefined\nTEL;type=CELL;type=VOICE;waid=5511999999999:+5511999999999\nEND:VCARD",
  "parsed": {
    "name": "Zappaz Test Contact",
    "firstName": "Zappaz",
    "lastName": "Test Contact",
    "phones": [
      { "number": "+5511999999999", "waid": "5511999999999", "types": ["CELL", "VOICE"] }
    ],
    "emails": [],
    "organization": null
  }
}
```

The outer name prefers `displayName`, then `FN`, then the name composed from `N`. Empty values and the literals `undefined` and `null` are not valid names. In a made-up example received with `N:;Maria;;;`, `FN:Maria` and `displayName: "Maria"`, the name is `Maria`, `firstName` is `Maria`, `lastName` is `null` and the phone number keeps its formatting, `+55 11 90000-0000`.

`parsed` holds `name`, `firstName`, `lastName`, `phones`, `emails` and `organization`. Missing scalar fields are `null`; missing lists are `[]`. `number` keeps its formatting; only a `tel:` prefix is removed. `waid` comes only from the vCard parameter and is never inferred from the phone number. The parser supports text vCard fields with CRLF, folded lines, escapes, and `TYPE` parameters that are repeated or separated by commas. Values with an explicit `ENCODING` need another decoder: the parser returns `parsed: null`, as it does for invalid vCards and those without readable fields. The original and the available name are kept, and the message is not interrupted.

The same extraction applies to `replyTo.contacts`, `inbound-message.upsert`, `outbound-message.upsert`, `messages.send`, global webhooks and the chat's REST and WebSocket DTOs. Normalization happens on arrival; reading the DTO returns the saved data without processing it again. In the DTO, every quote includes `contacts`, which is `[]` when there are none.

The phone numbers of a shared contact are not the sender's identity: never associate this data with the conversation's PN/LID. Showing or receiving the card does not save the contact in the address book.

### Location without coordinates

A place can hold only a name, address and URL. Example of a normalized webhook (it does not expose WhatsApp's raw content):

```json
{
  "event": "messages.send",
  "payload": {
    "message": {
      "id": "00000000-0000-4000-8000-000000000003",
      "messageId": "LOCATION123",
      "conversationId": "00000000-0000-4000-8000-000000000002",
      "chatId": "5511900000000@s.whatsapp.net",
      "remoteJid": "5511900000000@s.whatsapp.net",
      "lid": null,
      "fromMe": true,
      "isGroup": false,
      "sender": { "id": "5511888888888@s.whatsapp.net" },
      "timestamp": "2026-11-02T20:18:44.000Z",
      "status": "pending",
      "type": "location",
      "location": {
        "url": "www.google.com",
        "name": "Google São Paulo",
        "address": "Av. Brigadeiro Faria Lima 3477, São Paulo, SP, Brasil"
      }
    }
  },
  "session": { "id": "session-123", "status": "open", "jid": "5511888888888@s.whatsapp.net" }
}
```

`inbound-message.upsert` and `outbound-message.upsert` use the same location format. When available, `latitude` and `longitude` are also included in `location`.

### Media

```json
{
  "type": "audio",
  "media": {
    "mimeType": "audio/ogg; codecs=opus",
    "size": 12345,
    "duration": 12,
    "voice": true,
    "downloadPath": "/api/v1/session/session-123/message/ABC123/media/base64"
  }
}
```

The media fields are optional: `fileName`, `mimeType`, `size` (bytes), `duration` (seconds), `voice` (audio), `downloadPath` (when there is an ID) and `thumbnail`. The path is relative to the API origin and is not a public WhatsApp URL. Call it with `GET` and session, user or admin authentication. It returns JSON `{ "status": "success", "data": { "media": "<base64>", "mimeType": "image/jpeg", "fileName": null } }`; for the bytes, use the `/media/binary` route. Media without a record returns 404. With media persistence on, a file that is already saved can be read offline; without a saved file, or with persistence off, the session must be enabled and connected and the media must still be available in WhatsApp. WhatsApp IDs that are ambiguous within the session return 409. The chat uses the [scoped binary route](chat/media.md#persistence-thumbnails-and-downloads) and thumbnails, which do not change the webhook envelope.

### Templates and interactive messages

Native `templateButtonReplyMessage` replies are normalized as `type: "text"`, with `selectedDisplayText` in `text` and the original template's reference and content in `replyTo`. The `templateReply` field keeps `{ selectedId: string | null, selectedIndex: number | null }`, including index zero. This data is saved in `wa_messages.content` and sent in webhooks; the original envelope stays in `wa_messages.raw_content`. The app shows text with a quote, without another button card.

Hydrated templates, `templateMessage.interactiveMessageTemplate`, `interactiveMessage` and `buttonsMessage` use the same normalizer as message events and the chat. The main type stays `text`, `image`, `video` or `document`, with the text in `text` and the media in `media`. A media header uses the existing download and thumbnail flow; templates with only a body are recognized too. The `interactive` field adds the title, footer and actions:

```json
{
  "type": "text",
  "text": "Would you like more information?",
  "interactive": {
    "title": "Support",
    "footer": null,
    "buttons": [
      { "kind": "url", "text": "Learn more", "id": null, "url": "https://example.com" },
      { "kind": "reply", "text": "Yes", "id": "yes", "url": null }
    ]
  }
}
```

Links use only HTTP/HTTPS. Unsupported or invalid actions are classified as `unsupported`, without an actionable URL. An action that arrives without its own label has `text: null`. Messages from WhatsApp itself (`0@s.whatsapp.net`), including PSA videos, follow this format. The filter for internal stubs applies only to what the chat stores and does not suppress webhook events. Formats that are not recognized stay `unknown`.

#### Pix charges

Native `review_and_pay` buttons with `payment_settings[].type: "pix_dynamic_code"` and a valid code add `interactive.payment`, without producing an `unsupported` button for that action:

```json
{
  "referenceId": "Top-up",
  "currency": "BRL",
  "totalAmount": { "value": 1500, "offset": 100 },
  "items": [{ "name": "R$ 15.00 top-up", "quantity": 1 }],
  "pixCode": "example-pix-code"
}
```

`referenceId` comes from `reference_id`, `totalAmount` from `total_amount` and `items` from `order.items`. The amount is `value / offset`, not a fixed division by 100. The value is a non-negative integer, the offset and quantities are positive integers, and the currency has three uppercase letters. The body and footer stay in `text` and `interactive.footer`, and other actions are kept. Invalid JSON, missing required data and payments without a dynamic Pix code stay `unsupported` actions, without `payment`. The recipient's key, CPF and other details are not exposed in `payment`; the original envelope stays in `wa_messages.raw_content`.

#### Lists and replies

`listMessage` uses `type: "text"` and adds `interactive.list: { buttonText, sections: [{ title, rows: [{ id, title, description }] }] }`. A missing section title, row `id` or row `description` is `null`; a missing row title is an empty string; missing lists are `[]`. A list without its own button text has `buttonText: null`. `buttonsResponseMessage` and `listResponseMessage` put the selected text in `text`, with `selection: { kind: "button" | "list", id: string | null }`. The quote and its thumbnails are kept in `replyTo`. The chat sends list options and quick replies as **text with a quote**, not as a native protocol selection.

For example, the normalized content of a list is:

```json
{
  "type": "text",
  "text": "Choose a subject:",
  "interactive": {
    "title": "Support",
    "footer": null,
    "buttons": [],
    "list": {
      "buttonText": "View options",
      "sections": [
        { "title": "Subjects", "rows": [{ "id": "order", "title": "Order", "description": null }] }
      ]
    }
  }
}
```

### Polls, albums, invites and notices

Albums, notices and unavailable messages have no text in WhatsApp, so the server fills `text` in English (for example, `Media album` and `Contact blocked`). The wording can change: tell these messages apart by `type`, `system` and `unavailable`, not by the text.

- `pollCreationMessage`, V2 and V3: `type: "poll"`, the question in `text`, and `poll: { name, selectableOptionsCount, options: [{ name, hash, votes }], votes: [{ voterId, fromMe, selectedOptions, timestamp }] }`. Hashes are the base64 SHA-256 of the option names; the selections received are hashes, not text. Only each voter's current vote counts; an empty selection removes the vote. A limit of `0` allows multiple choices. Results reflect only the votes received and do not guarantee WhatsApp's total. Encryption keys are not exposed.
- `albumMessage`: `type: "album"` and `album: { expectedImageCount, expectedVideoCount }`. It groups media and has no file or download path. Zero counts do not prove an empty album. The media are separate messages.
- `groupInviteMessage`: `type: "group_invite"`, the caption in `text`, which is left out when there is none, and `groupInvite: { groupJid, name, expiresAt, url, thumbnail }`. `name` is `null` when WhatsApp does not send it. The link exists only when there is a valid invite code; it is not inferred from the JID. The JPEG thumbnail is validated. An invite in an individual conversation does not create a group conversation.
- `DISAPPEARING_MODE`: `type: "system"`, readable text and `system: { kind: "disappearing_mode", duration, blocked: null }`. The duration is in seconds; zero turns it off. A missing or invalid value gives `null`, not zero.
- `BLOCK_CONTACT`: `type: "system"` and `system: { kind: "block_contact", duration: null, blocked: boolean | null }`. The notice does not perform a block in WhatsApp.
- An envelope without a message, stub or final location: `type: "unavailable"`, with `unavailable.reason: "missing_content"`. `placeholderMessage.MASK_LINKED_DEVICES` uses `reason: "linked_device"`. These envelopes hold no content to recover.
- `finalLiveLocation`: `type: "location"`, the available coordinates in `location`, with `ended: true` and no `text`; zero coordinates are kept.

Reactions and receipts attached to the history are kept in the optional `reactions` (`{ senderJid, fromMe, emoji, timestamp }`) and `receipts` (the message reference plus `recipientId`, `deliveredAt`, `readAt` and `playedAt`). A zero receipt timestamp means absence (`null`), never a read in 1970. Sharing and reporting tokens, secrets and device information stay in the internal raw envelope and never become visible content or public normalized fields.

Example of poll content before any votes:

```json
{
  "type": "poll",
  "text": "Do you confirm?",
  "poll": {
    "name": "Do you confirm?",
    "selectableOptionsCount": 1,
    "options": [{ "name": "Yes", "hash": "haOas0XWcv+MqbnGh2863Kz0XufB4tvSQI/TOL1V4H4=", "votes": 0 }],
    "votes": []
  }
}
```

## Statuses, reactions and receipts

These events share a message reference: `{ id, chatId, remoteJid, lid, fromMe }`, where `id` is the WhatsApp ID.

- `messages.update`: `payload.messages` holds the reference plus `status` (a receipt in a private chat) or `pollVotes` (a vote, in the vote format above). An edit or a deletion for everyone sends only the reference; read the message for its current content. The chat applies votes per voter to the stored poll. whatsmeow's internal update fields are not exposed.
- `messages.reaction`: `payload.reactions` holds the reference plus `sender: { id, fromMe }`, `emoji` and `timestamp`. The reference identifies the target message; `sender` identifies who reacted. `timestamp` is ISO UTC or `null`; an empty emoji removes the reaction. Your own reactions have `fromMe: true`, from the phone, the [API](api.md#reacting-to-a-message) and MCP alike.
- `message-receipt.update`: `payload.receipts` holds the reference plus `recipientId`, `deliveredAt`, `readAt` and `playedAt`. Missing dates are `null`.

## Other events

These events are forwarded outside the normalized message contract, in the stable formats below. WhatsApp credentials are strictly internal and are never forwarded.

| Event | Payload | When it is emitted |
| --- | --- | --- |
| `connection.update` | `{connection, qr, isNewLogin, lastDisconnect}` | connection change or QR code |
| `messages.update` | `{messages: [{reference, status?, pollVotes?}]}` | receipts, revocation, edit or votes |
| `message-receipt.update` | `{receipts: [{reference, recipientId, deliveredAt, readAt, playedAt}]}` | receipts in groups and lists |
| `messages.reaction` | `{reactions: [{reference, sender, emoji, timestamp}]}` | reaction |
| `messages.delete` | `{keys: [...]}` or `{jid, all: true}` | delete for me, or clear the conversation |
| `messages.media-update` | `[{key, media, error}]` | new attempt to fetch media |
| `messaging-history.set` | `{syncType, progress, chunkOrder, conversations, contacts, messages}` | full history, only with full sync on, and [older messages](chat/messages.md#older-messages-from-the-phone) that were asked for (`syncType` `ON_DEMAND`); the last three are counts |
| `chats.update` | `[{id, archived?, muteEndTime?, pinned?, unreadCount?}]` | conversation state |
| `chats.delete` | `[jid]` | conversation deleted |
| `contacts.upsert` | `[{id, lid, phoneNumber, name}]` | address book contact |
| `contacts.update` | `[{id, notify}]` or `[{id, imgUrl}]` | name or picture |
| `groups.upsert` | `[group]` | joined a group |
| `groups.update` | `[{id, author, ...changed fields}]` | group data |
| `group-participants.update` | `{id, author, participants, action}` | `add`, `remove`, `promote` or `demote` |
| `presence.update` | `{id, presences}` | presence |
| `call` | `[call]` | call |
| `blocklist.set` | `{blocklist}` | block list |
| `blocklist.update` | `{blocklist, type}` | `add` or `remove` |
| `labels.edit` | `{id, name, color, deleted, predefinedId}` | WhatsApp label |
| `labels.association` | `{association, type}` | label link |

In `connection.update`, `lastDisconnect` is `{statusCode, reason, date}` when `connection` is `close`, and `null` otherwise. `statusCode` can be `null`. When a connection could not be opened, `reason` is `connect_failed`. For a session that is already paired, a `connecting` follows at once: the server tries again by itself after a pause, up to 10 times. When no `connecting` follows, the session stays disconnected. A global webhook gets only the `close`; the `status` of the session in the API is `connecting` while the server still tries. A connect request during the pause tries at once and starts the count again, so do not answer each `connect_failed` with one. When the device is removed on the phone, `statusCode` is `401` and `reason` is `logged_out`. The server then still deletes the messages and media of the session. A connect request during that time waits until it has finished, and then answers with the QR code. After 30 seconds of waiting it answers 503 `SESSION_LOGGING_OUT`: repeat the call. A logout, disable, archive or deletion that is requested through the app or the API sends no `connection.update`.

In `messages.media-update`, `media` is `{directPath}` and `error` is `{code, message}`; one of the two is `null`.

The `chats.upsert`, `chats.phoneNumberShare` and `group.join-request` events are accepted in the configuration but are never emitted.

Treat payloads and logs as potentially sensitive.

## Session and global webhooks

Session and global webhooks receive the same `event`, `payload` and `session` for the events above, except in two cases. For `connection.update`, global webhooks:

- receive no `payload`; the new state is in `session.status`;
- are not called while the connection is `connecting`, which includes QR codes.

When a session is open but its JID is not known yet, a global webhook waits up to 5 seconds for it and then drops the event; a session webhook is sent with `jid: null`.

## Logs and retries

Session logs store the content that was sent, except that a NUL character (`\u0000`) in a text is stored as `\ufffd`. A retry sends it again as stored, without normalizing it again or downloading media, to the URL recorded in the log. The `session` object reflects the current state at the time of the retry.

`remoteJid` and `lid` do not depend on the addressing mode. In LID mode, for example: `chatId="123456789012345@lid"`, `remoteJid="5511999999999@s.whatsapp.net"`, `lid="123456789012345@lid"`. In PN mode, the last two fields hold exactly the same values.

In `inbound-message.upsert`, `outbound-message.upsert` and `messages.send`, `payload.message.messageId` is the WhatsApp ID and `payload.message.id` is the internal UUID. Early versions sent the WhatsApp ID in `payload.message.id` and had no `remoteJid` or `lid`; there is no alias for that format. Old logs are sent again exactly as they were stored, so a consumer can still receive the earlier format when it retries them.

The `logs.entry` WebSocket event carries log records; it is not a stream of WhatsApp messages. See [Realtime](realtime.md).
