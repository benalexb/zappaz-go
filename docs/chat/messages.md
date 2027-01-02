# Chat messages

[← Chat](README.md)

## History and pagination

`GET /api/v1/session/:sessionId/conversations/:conversationId/messages` accepts `limit` (1–100, default 50) and **`before` or `after`, never both**:

1. With no cursor, it returns the latest messages in chronological order.
2. For earlier ones, send `before=boundaries.first`, or the `page.nextCursor` of the backward pagination.
3. For later ones, send `after=boundaries.last`; continue with `page.nextCursor` while `hasMore=true` in that direction.

```json
{"status":"success","data":[],"page":{"nextCursor":null,"hasMore":false},"boundaries":{"first":null,"last":null}}
```

Cursors are opaque and signed: keep the session, conversation, direction and filters, URL-encode them, and do not build them yourself. The empty example shows only the envelope. The interface schemas are in `web/src/lib/chat`, and the HTTP contract is in `/openapi.json`.

## Older messages from the phone

`POST /api/v1/session/:sessionId/conversations/:conversationId/messages/older` asks WhatsApp on the phone for up to 50 messages before the oldest stored one. It takes no body, works with `syncFullHistory` on or off, and answers when the messages are stored:

```json
{"status":"success","data":{"imported":50,"hasMore":true}}
```

Then read your oldest page again and go on with its `nextCursor`, and repeat the call while `hasMore` is `true`. `imported` can be 0 while `hasMore` is `true`: the phone also counts messages that are not stored, such as notices in a group, and the next call goes on after them. The phone must be online. If it does not answer within 30 seconds, the response is a 504 `PHONE_NOT_RESPONDING`; messages that come later are still stored. A conversation without stored messages returns `imported: 0`, because WhatsApp needs a message to start from. So does one that was deleted in Zappaz when the older messages are from before the deletion.

In the chat, **Get earlier messages from the phone** appears above the first message once all the stored ones are loaded. The messages have `source: "history"`, so they are not unread and send no `inbound-message.upsert` or `outbound-message.upsert` webhook. The webhook `messaging-history.set` announces them with the `syncType` `ON_DEMAND`. `MESSAGE_RETENTION_DAYS` counts from the import. Their attachments are downloaded [as usual](media.md#persistence-thumbnails-and-downloads).

## Normalized content

The DTO accepts `poll`, `album`, `group_invite`, `system` and `unavailable`, and always includes the nullable fields `poll`, `album`, `groupInvite`, `system`, `unavailable`, `selection` and `interactive`. The formats follow the [normalization shared with webhooks](../webhook-payloads.md#polls-albums-invites-and-notices). Data is normalized when it arrives. The server does not normalize `raw_content` again, support old DTOs or convert old `unknown` messages.

A message that came from a click-to-WhatsApp ad has `ad` ([contract](../webhook-payloads.md#click-to-whatsapp-ads)). Unlike the fields above, it is left out when there is no ad. The interface does not show it.

Hydrated and interactive templates keep their text, title, footer and buttons in `interactive`. The main type stays `text`, `image`, `video` or `document`. Video headers with a `staticUrl` use whatsmeow's download and decryption. The interface reuses the text and media cards, and URLs open only over HTTP/HTTPS. Quick replies send text with a quote through the normal flow, not a native selection payload. Unsupported actions are disabled.

Native `review_and_pay` charges with `pix_dynamic_code` use `interactive.payment` ([contract](../webhook-payloads.md#pix-charges)). The card shows the charge number, the items and quantities, Pix as the method, the total computed as `value / offset`, the body, the footer and the time and status. **Copy Pix code** copies the full code and reports success or failure; it starts no payment and shows no key or CPF. Invalid data and other payment methods remain unsupported actions. This applies to messages normalized on arrival; existing history is not reprocessed.

Lists use `interactive.list`. Native button replies (`templateButtonReplyMessage`) are text with a quote; `content.templateReply` keeps the option's ID and index and, when available, the thumbnails of the quoted template. The normalizer also recognizes `templateMessage.interactiveMessageTemplate`, classic buttons and lists and their replies, V1/V2/V3 polls, albums, invites and final live locations. The structured data is in `wa_messages.content`.

Votes in `messages.update` replace the voter's previous vote, respecting timestamp and removal, and invalidate once stored. Reactions from history keep their versions, so earlier events do not overwrite them. Secrets, per-device receipts and technical tokens never become visible content.

Shared contacts always include `name`, `vcard` and `parsed`; what is missing or cannot be read is `null`. `parsed` has the first name, last name, phone numbers (`number`, `waid`, `types`), emails and organization. Extraction happens only on arrival, in the same way for single messages, lists and `replyTo.contacts`; quotes include `contacts: []` when there are none. `parsed:null` means no readable data, invalid content or an unsupported encoding; the original is kept. The interface saves nothing to the [address book](contacts.md) automatically, and does not link the sender by the phone numbers in the vCard.

Image and video quotes can include `replyTo.media.thumbnail` (validated base64 JPEG) and a nullable `replyTo.fromMe`. The interface shows the preview without downloading the file, and can reuse the original message's thumbnail when it is loaded in the history.

## Internal notices and display

The stubs `E2E_ENCRYPTED`, `E2E_ENCRYPTED_NOW`, `BIZ_COEX_PRIVACY_TRANSITION`, `BIZ_PRIVACY_MODE_INIT_FB`, `BIZ_COEX_PRIVACY_INIT`, `CHAT_PSA`, `BIZ_PRIVACY_MODE_TO_FB`, `BIZ_BOT_1P_MESSAGING_ENABLED` and `BIZ_CUSTOMER_3PD_DATA_SHARING_OPT_OUT_MESSAGE` are ignored in live and history ingestion, before any contact, conversation or message is created. The last one is the notice that data sharing is off in business conversations that come from Meta ads. The code uses whatsmeow's constants. This does not stop history summaries from creating conversations, and it does not clean existing records.

`REVOKE` marks as deleted the message named by `messageStubParameters[0]`, or by its own key, without creating a message or conversation. `DISAPPEARING_MODE` and `BLOCK_CONTACT` are `system` notices. Messages without content and `MASK_LINKED_DEVICES` placeholders are `unavailable`. Other `unknown` messages keep `raw_content` for investigation. Content from `0@s.whatsapp.net` is kept; only the `CHAT_PSA` stub is ignored.

Numeric stub `224` is not in the enum of the whatsmeow version the project uses. It stays `unknown`, with `raw_content` kept, and is neither discarded nor read as a deletion. The chat's filter does not suppress webhook events.

`protocolMessage` envelopes do not become messages. Edits and deletions with a target update that record. Other controls, including `EPHEMERAL_SYNC_RESPONSE`, are ignored by the chat, do not add to the unread count and do not change the last message. The webhook flow is independent. Old records are not cleaned automatically.

The chat shows templates, expandable lists, polls with the results received and your own choice, invites and notices. It does not let you vote or join groups automatically: polls tell you to use WhatsApp, and invites offer only a valid link that has not expired. In the DTO, `groupInvite.name`, a button's `text` and a list's `buttonText` are `null` when WhatsApp sent none, and the interface shows a default in its own language. For `album`, `system` and `unavailable`, the DTO's `text` is a placeholder for API clients; the interface builds its own text from the other fields. `album` groupers are hidden, with no bubble or day separator of their own; the photos and videos stay visible.

Locations without coordinates keep the name, address and URL. In the DTO, missing `latitude` and `longitude` are `null` (webhooks omit them). The card uses a validated JPEG thumbnail and opens Google Maps by coordinates or by a search for the name and address. Without either, it accepts only a valid HTTP(S) URL, and otherwise creates no link. It uses no embed, API key or remote images. A live location shows the point received, without continuous tracking; `location.ended` is `true` once sharing is over.

Links with metadata from WhatsApp show the title, a description of up to three lines, the domain and a validated JPEG thumbnail. The original text goes below, at a width suited to the phone, with the time in the footer. Without metadata, only the text appears. The interface fetches nothing to build a preview, and YouTube keeps its existing player with no duplicate card. Links open with `noopener noreferrer`. When you send or edit a text with a link, the server requests the first URL through the [protected transport](../api.md#external-url-safety) for its title and description; it downloads no images.

## WhatsApp formatting

Received and sent messages, and captions, interpret `*bold*`, `_italic_`, `~strikethrough~`, code between backticks and monospace between triple backticks. Different styles can be combined; code keeps markers and URLs literal. Quotes show the formatting too, but without interactive links inside the navigation button.

Valid HTTP/HTTPS URLs without credentials are clickable, with `noopener noreferrer`. Punctuation around a URL is not part of the target; balanced parentheses in the URL itself are kept. Line breaks and spaces are preserved. Unclosed markers, markers inside words and Markdown's doubled markers stay literal. Headings, tables and HTML are not interpreted.

The display uses React nodes. It injects no HTML and does not change the text that is stored, sent or copied. Signatures such as `*Lucas - Finance:*` appear in bold. Link and YouTube cards stay available, except for URLs inside code.

Link preview cards are 16 to 22 rem wide when there is room, and shrink to fit the bubble in smaller panels and screens. Titles, descriptions, URLs and the message text wrap within that width without stretching it. Text links without a card, and YouTube cards, keep their own display.

### Stored link detection

`wa_messages.has_link` is a required boolean in the database, `hasLink` in the DTO, with `false` as the database default. When a received, sent or synced message is stored, the value considers a valid link preview, or HTTP/HTTPS URLs in the text or caption. Edits compute it again and deletions clear it; receipts, status changes and duplicates do not reclassify the content.

The server's detection follows the same rules as the interface parser in `web/shared/whatsapp-format.ts`: it recognizes links inside styles, keeps balanced parentheses, and ignores URLs inside code and targets with credentials. It visits no site to classify a message. A message with several links is a single item in the library; media with a link in its caption can appear in both the media and links tabs.

Nothing is detected or adapted retroactively on reads.

## Sending and the composer

Enter sends, or first shows a [translation](translation.md#messages-that-the-person-writes) when that is on in the chat; Shift + Enter adds a line. Drafts are kept per session and conversation in the tab's `sessionStorage`, so they survive failures and a page reload. The composer is a single surface, with the text above and the actions below, and shows no permanent hint for the shortcut. The footer appears only when sending is unavailable or the counter is near the limit.

The floating surface follows the selected theme's corner radius (`--radius`) and border color (`--input`). The inner textarea has no border, to avoid a double outline.

Chat text has a body of up to 32 KiB and 1–4096 characters that are not all blank. A send returns HTTP 201 with `{status:'success',data:MessageDTO}`. `clientRequestId` matches the optimistic send; after a timeout or 5xx, the POST is never repeated automatically. The message then shows as uncertain, because it may have been sent. A request that the server refuses (4xx) shows as not sent, with the reason, for example that the number is not on WhatsApp; a 401 or 403 closes the chat instead. When WhatsApp knows the contact by another form of the number ([API](../api.md#recipients-without-whatsapp)), the contact and the chat take that number. If that number already has a chat, the message goes there, and both chats stay. A notice then offers to open that chat, because the open one does not show the message. Uploads and recording are in [media](media.md).

## Mentions

In a [group](conversations.md#groups), typing `@` in the composer, in the caption of a file or in the edit field opens the list of its members above the field. It filters by name and phone number, ignoring case and accents. Arrow keys navigate, Enter or a click inserts the name **without sending**, and Esc closes. An `@` inside a word, as in an email address, does not open it. When two members have the same name, the list adds the phone number, or the number of the LID, to both.

The field shows `@Maria`. The send has `@` and the user part of the member's JID in the text, and the JID in `mentions`:

```json
{"text":"Hi @123456789012345","mentions":["123456789012345@lid"],"clientRequestId":"00000000-0000-4000-8000-000000000001"}
```

Only chosen members are mentioned: `@Maria` typed by hand is text. The chosen members are kept with the draft in `sessionStorage`. The limit of 4096 characters applies to the text that is sent.

`mentions` accepts up to 100 JIDs or phone numbers of up to 128 characters. The server does not compare it with the text. The [media route](media.md) and the edit accept it too. An edit from the interface sends the members that are still in the text, and those that never had a number in it.

An edit that arrives from WhatsApp is applied only when it comes from the author of the message, and a deletion only from the author or an admin of the group. To know whether someone else is an admin the server asks WhatsApp, and without an answer the message stays.

In a message, a caption, a quote, a link of the library and a copied text, the interface replaces the number of each JID in `mentions` with the name of the member. A number without a known name stays. The conversation list and the library of all conversations show the numbers, because the members of those groups are not loaded.

## Emojis by name

Typing `:` and at least two characters of a name, such as `:smile`, in the composer, in the caption of a file or in the edit field opens a list of up to 20 emojis above the field. Arrow keys navigate, Enter or a click inserts the emoji **without sending**, and Esc closes. The closing colon inserts at once when the name is complete: `:tada:` becomes 🎉.

- The names are those of the emoji picker, in the language of the interface and in English, without looking at case or accents. `_`, `-` and nothing at all stand for a space: `:red_heart`, `:redheart`.
- The usual shortcuts of Slack, Discord and GitHub for the most used emojis, such as `:+1:` and `:heart_eyes:`, work in every language and come first. They are in `web/src/lib/chat/emoji-shortcuts.ts`.
- A `:` after a letter, a number, `/` or another `:` does not open the list, so times and links stay as they are. Neither do `:D`, `:P`, `:)` and `:-)`, and Zappaz does not turn them into emojis. Without a match, Enter sends as usual.
- A number is not a name: Enter sends `Total :50`. Only `:100:` becomes 💯, with its closing colon.
- Ctrl+Z does not bring back the name that an emoji replaced. Only the part of a name before the caret is replaced.
- A name that is pasted, or typed with its closing colon before the names have loaded, stays as text.
- The list has no skin tones, and what it inserts does not appear under the recent emojis of the picker. The button next to the field has both.

Only the web app does this. The server does not change a text with `:name:`.

## Signature

Under **Session settings** on the session's page, set the name and turn on signing by default. The composer has a **Sign message** switch that shows and saves the session's `config.signatureEnabled`, so it applies to other conversations and to sends that inherit this default. Set the name in the session before you turn it on from the chat. During the update, sending text is blocked until the configuration is loaded again. Errors keep the saved value and are shown in a toast.

The server adds `*Signature name:*`, with the colon added automatically, and a line break before the text, without changing the draft. It also works with quick messages and quoted replies sent as text. Audio, media and captions are not signed.

The conversation's text endpoint accepts `signMessage?: boolean` and `signatureName?: string`, besides `text`, `clientRequestId` and the optional quote. Overrides apply only to that send and follow the [shared signature rules](../api.md#text-message-signature).

## Quick messages

Each WhatsApp session has its own catalog, like labels, stored in `wa_quick_messages`. It belongs to neither the user nor the conversation. Deleting the session removes its catalog by cascade; deleting a shortcut does not change drafts or sent messages.

Required fields: `name` (a friendly name, up to 60 characters), `command` (up to 40 characters, without `/`; ASCII letters, digits, hyphen or underscore, starting with a letter or digit) and `message` (1–4096 characters, not only spaces). The name and command are trimmed; the command is lowercased and unique within the session. The message keeps its spaces and line breaks. Different sessions can use the same commands.

| Method | Route | Response |
| --- | --- | --- |
| GET | `/api/v1/session/:sessionId/quick-messages` | 200, `{status:'success',data:[...]}`, the full list ordered by name and ID |
| POST | `/api/v1/session/:sessionId/quick-messages` | 201, the created record |
| PATCH | `/api/v1/session/:sessionId/quick-messages/:quickMessageId` | 200, the updated record; send all three fields |
| DELETE | `/api/v1/session/:sessionId/quick-messages/:quickMessageId` | 200, `{status:'success',data:{quickMessageId}}` |

POST and PATCH take, for example, `{"name":"Welcome","command":"hello","message":"Hello! How can we help?"}`. The record returned in `data` includes `id` (UUID), `sessionId`, the three fields and the ISO dates `createdAt` and `updatedAt`. Access works as for labels: the owner or an admin by cookie, or an authorized global or session API key. It needs neither a WhatsApp connection nor an enabled session. Invalid input returns 400, a repeated command 409 `QUICK_COMMAND_TAKEN`, and an ID that does not exist or belongs to another session 404.

In the composer, typing `/` at the start of an empty field opens shadcn's Command menu above the input. `/shortcut` filters at once by name and command, ignoring case and accents. The menu shows the command, name and preview. Arrow keys navigate, Enter inserts the text **without sending**, Esc closes, and Shift+Enter still adds a line break. With no results, Enter does not send the command. URLs and ordinary text do not open the menu. Focus stays in the composer, and the insertion replaces the command with the full content, keeping quotes and the normal send flow.

The **Quick messages** button, next to attachments and audio, opens management, with search, create, edit and a confirmed delete. When the session changes, the modal closes and the suggestions switch to the new session's catalog. The atoms in `web/src/atoms/quick-messages.ts` use HTTP services and a separate cache per session. Confirmed changes publish `app.invalidate` with `resource:'quick-messages'`, which updates only that catalog in other authorized tabs; mutations also invalidate the local cache.

## Actions and deletion in WhatsApp

Confirmed messages that are not deleted have an actions arrow in the top right corner, visible on hover or focus and always available on touch. You can reply with a quote, copy the text or caption (the [translation](translation.md) while the bubble shows it, and the [text of a voice message](translation.md#voice-messages)) and, for your own messages, choose **Delete for everyone** and confirm.

The quote appears above the composer, can be canceled, and goes with text, attachments and audio. It is separate for each session and conversation and survives failures.

`DELETE /api/v1/session/:sessionId/conversations/:conversationId/messages/:messageRecordId` asks WhatsApp to revoke your own message in one of the session's visible conversations. It needs the session enabled and connected. It returns `{status:'success',data:MessageDTO}` with the deleted message, and changes the record only after WhatsApp accepts; failures are reported. Once the deletion is on its way, it goes on even if the request ends. This is not the same as [deleting the conversation locally](conversations.md#permanent-local-deletion). `messageRecordId` is the internal UUID, not the WhatsApp ID `messageId`.

## Text editing

`PATCH /api/v1/session/:sessionId/conversations/:conversationId/messages/:messageRecordId` takes `{"text":"Updated text"}` and the optional `mentions` of the [integration API](../api.md#editing-a-text-message). It uses the internal UUID, limited to the session and conversation, and returns HTTP 200 with `{status:"success",data:MessageDTO}`. The integration API also edits by WhatsApp ID, with the same rules for what can be edited.

Only your own text messages, text replies included, can be edited. The quote, identity, time, status and reactions are kept, and so are the mentions, except the ones whose `@number` the edit removes from the text; `editedAt`, the content, links and revision are updated on the original record. An edit creates no new bubble, does not apply the signature again, and does not change received or deleted messages, media, captions or interactive templates. The new text has 1–65,536 characters, not only spaces. The session must be enabled and connected, or the route returns 409; WhatsApp's own editing limits still apply.

The menu offers **Edit message** for your own confirmed texts. The modal shows the original message, its quote included, a filled-in input and the confirmation; Enter saves and Shift+Enter adds a line. Empty or unchanged text cannot be confirmed. While it sends, a second submit and closing are blocked, and failures keep the draft. On success, the bubble shows **Edited**, other tabs sync over the WebSocket, and the history does not scroll to the end. A deletion received while you edit blocks saving.

There is a single modal instance, at the chat level. Menus only select the message in `chatEditMessageAtom`; no bubble controls or mounts its own edit modal. Closing the modal, changing the conversation or session, or leaving the chat clears the selection and discards the edit draft.

## Scrolling

Opening a conversation, or finishing a text, audio or attachment send, goes to the last message, even after you were reading earlier ones. A send that finishes in another session or conversation does not move the current one.

A ResizeObserver follows height changes (media and the return from attachments included) while you are at the end. Scrolling up stops the follow for received messages and updates; pagination keeps the position, except when a new send asks for the end. The history remembers its automatic position: a late scroll event at that position does not stop the follow when images make the content taller. Only a real change of position does.

While you read earlier messages, the first message that begins in the visible part keeps its place when something above it changes its height, such as a [translation](translation.md) or an image. A message that fills the whole visible part keeps its place too.

Scrolling does not mark messages as read; see [local read state](conversations.md#local-read-state).
