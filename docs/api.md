# Integration API

The Zappaz API answers at `http://localhost:3001`. This guide covers authentication, WhatsApp sessions, sending by number, groups, privacy, webhooks and administration.

The REST contracts used by the chat are split by domain: [contacts](chat/contacts.md), [conversations](chat/conversations.md), [labels](chat/labels.md), [messages](chat/messages.md) and [media](chat/media.md). Only the documentation is split: the routes stay under `/api/v1/session/:sessionId` and keep their permissions.

## Authenticating an integration

Send **`x-api-key: YOUR_API_KEY` on every request**. The integration API needs no login and no session cookies.

1. In the app, open **API keys** and create a key, either global or restricted to one session.
2. Save the secret shown at creation and use it only on the integration's server.
3. Send the value directly in the `x-api-key` header, without the `Bearer` prefix. Do not use `Authorization: Bearer`.

```sh
curl 'https://zappaz.example.com/api/v1/session/SESSION_ID/webhook' \
  -H 'x-api-key: YOUR_API_KEY'
```

Replace the domain with the URL of your installation and the ID with the authorized session. Restricted keys reach only the chosen session. Global operations need a global key, and administrative operations also need the `ADMIN` role. The native `/api/auth/*` endpoints for account, keys and users serve the app and require a login cookie; they are not part of this integration flow.

## Main endpoints

```text
POST /api/v1/session/:sessionId/connect
POST /api/v1/session/:sessionId/message/text
POST /api/v1/session/:sessionId/message/image
PATCH /api/v1/session/:sessionId/message/:messageId
GET  /api/v1/session/:sessionId/messages
GET  /api/v1/session/:sessionId/messages/:messageId
GET  /api/v1/session/:sessionId/group/:jid/messages
GET  /api/v1/session/:sessionId/webhook
POST /api/v1/session/:sessionId/webhook
POST /mcp
```

Routes with the general limiter allow **100 requests every 5 seconds** per transport IP. They return `RateLimit-*` headers, and a 429 also carries `Retry-After`. The routes without it are the global webhooks, `GET` and `POST /api/v1/session`, the admin session routes other than update and removal, `/docs`, `/openapi.json`, `/health` and the `/api/ws` WebSocket.

In production, `/api/auth/*` has its own limits per IP and path: **5 login attempts every 10 minutes**, 3 password or email changes every 10 seconds, and 100 requests every 10 seconds on the other paths. Its 429 responses carry `X-Retry-After`.

`X-Forwarded-For` is not used. `X-Real-IP` is trusted only with `TRUST_PROXY=true` and access restricted to the proxy. When a 429 carries `Retry-After` or `X-Retry-After`, wait that long. A 429 from an API key limit, a capacity limit or a quota carries neither.

AI clients can use the [built-in MCP server](mcp.md), with chat, message, group and webhook tools in the same process. External events are in [WhatsApp webhook payloads](webhook-payloads.md); interface events are in [realtime](realtime.md).

## Interactive reference and OpenAPI

Open **`/docs`** to use Scalar; the app's login session is enough to open that page. To download **`/openapi.json`** from an integration, send `x-api-key` with an authorized global key. Both routes are private (`Cache-Control: private, no-store`).

The reference groups the routes into **API** (WhatsApp integration), **Chat** (contacts, conversations, labels and messages) and **Admin** (including user management). Authentication and account routes do not appear in Scalar or in the OpenAPI document, but they remain available according to their permissions. There is no separate public reference at `/api/auth/reference`. The page includes the specification in the authenticated HTML and exposes no credentials.

Each operation includes authentication, required params with examples, query, body, cURL and pagination. `required`, `default`, `enum`, `minLength`, `maxLength`, `minimum` and `maximum` describe the fields and their limits. Rules that JSON Schema does not express well, such as `before` and `after` excluding each other or the file in a multipart body, are in the operation's notes.

In Scalar, open **Authentication**, select **`userApiKey`** and paste only the key's value. The viewer sends `x-api-key` automatically; you do not need cookies to test integrations. Use a global key or one restricted to the session, depending on the operation. Calls go straight to the current server, with no proxy; the viewer's JavaScript comes from the Scalar CDN.

The specification is a versioned OpenAPI document embedded in the process. It is not built from the route schemas on each request.

The webhook payloads section shows the `event/payload/session` envelope, `replyTo` replies, media and thumbnails, statuses, reactions, receipts, PN/LID, optional fields, downloads and retries. See the [webhook contract](webhook-payloads.md).

### Session webhooks through MCP

MCP offers `get_webhooks`, `create_webhook`, `update_webhook` and `delete_webhook` for session webhooks, even while WhatsApp is disconnected. Authenticate with `x-api-key: YOUR_API_KEY`: the `user` preset requires a global key and takes `sessionId` in the tools. In the `session` preset, a key restricted to the session is enough; an authorized global key also sends `x-zappaz-session-id`. Neither preset gives access to global webhooks. See [MCP presets and examples](mcp.md#webhooks-by-preset).

### Global webhooks (administrator)

- `GET /admin/webhook`: all global webhooks in an array, without pagination.
- `POST /admin/webhook`: creates one (201).
- `PUT /admin/webhook/:webhookId`: updates one.
- `DELETE /admin/webhook/:webhookId`: removes one.

Send `x-api-key: YOUR_API_KEY` with an administrator's global key; regular users and restricted keys have no access. Enabled global webhooks receive the selected events from every session. `enabled` defaults to `false`, and omitted events are set to `false`, so send the whole configuration you want. Session webhooks stay at `/api/v1/session/:sessionId/webhook`.

## Reading stored messages

`GET /api/v1/session/:sessionId/messages` lists stored messages, without groups. It accepts the optional filters `conversationId` (UUID), `phoneNumber` (digits only with country code, up to 15), `lid` (full JID `12345@lid`) and `jid` (full PN or LID JID). Combined filters use AND: all of them must match the same conversation. The PN/LID identity is resolved through the session's stored contacts, without inferring a phone number from a LID and without creating contacts.

Every listing is paginated: `limit` from 1 to 100 (default 50) and either `before` or `after`, never both. Without a conversation filter it lists the session. The response is `{status:"success",data:MessageDTO[],page:{hasMore,nextCursor},boundaries:{first,last}}`. Cursors are tied to the session and the filters and cannot be reused in another query. There is no `type` filter. Ordering and cursors follow the [message history](chat/messages.md#history-and-pagination).

`GET /api/v1/session/:sessionId/messages/:messageId` looks a message up by its **WhatsApp ID** and requires at least one of the conversation filters above. It returns `{status:"success",data:MessageDTO}`, or 404 if that scope has no such message. Invalid parameters return the standard validation error.

```text
GET /api/v1/session/my-session/messages?phoneNumber=5511999999999&limit=50
GET /api/v1/session/my-session/messages/ABC123?jid=5511999999999%40s.whatsapp.net
```

Both endpoints require session authentication and authorization, but not a connected WhatsApp. They reuse the [chat message DTO](chat/messages.md) and do not change the per-conversation history or the GET by `messageRecordId` (internal UUID). In webhooks, `message.id` and `message.conversationId`, when not null, let you call these endpoints directly; see [payloads](webhook-payloads.md).

## Reading group messages

`GET /api/v1/session/:sessionId/group/:jid/messages` lists the stored messages of one group. `jid` is the group's JID (`120363000000000000@g.us`), URL-encoded. It reads the database, so it also works while the session is disabled or disconnected.

It accepts `limit` and `before` or `after`, and answers with the envelope of the [message history](chat/messages.md#history-and-pagination). Cursors belong to the session and the group. Two fields differ from a private conversation:

- `sender` identifies the participant who wrote the message.
- `media.contentPath` points to `GET /api/v1/session/:sessionId/message/:messageId/media/binary`, because the chat media route does not serve groups while `ignoreGroups` is on.

A session returns only what it stored:

- With `ignoreGroups=true` it does not store new group messages that it receives. Messages it sent, imported history and messages stored earlier are still listed.
- History from before pairing needs `syncFullHistory=true`.
- `MESSAGE_RETENTION_DAYS` removes old messages.

The answer is 404 (`NOT_FOUND`) when the session has no record of the group, and 400 when `jid` is not a group. The [chat](chat/conversations.md#groups) shows the same groups while `ignoreGroups` is off. MCP has the same query as [`list_group_messages`](mcp.md#reading-group-messages).

## Editing a text message

`PATCH /api/v1/session/:sessionId/message/:messageId` edits the text of one of your own stored messages. `messageId` is the **WhatsApp ID of the original message**, not its internal UUID. Send `x-api-key: YOUR_API_KEY` with a global key or one restricted to the authorized session. The session must be enabled and connected.

```sh
curl -X PATCH 'http://localhost:3001/api/v1/session/SESSION_ID/message/WHATSAPP_ID' \
  -H 'x-api-key: YOUR_API_KEY' \
  -H 'Content-Type: application/json' \
  -d '{"text":"Hello! Updated text."}'
```

The body accepts `text` and, optionally, `mentions`. `text` has 1–65,536 characters, not just whitespace; spaces and line breaks are kept. Send the full text, including the signature if you want to keep it: an edit does not reapply the session signature. Plain text and text replies can be edited, and the quote is kept. Received messages, deleted messages, media and captions, and interactive templates cannot. WhatsApp's own editing restrictions still apply.

Without `mentions`, the message keeps its mentions, except the ones whose `@number` the edit removes from the text. With it, the list replaces the current one, in the [format of a send](#mentions). To mention someone new, send the whole list and write the `@number` in the text; `[]` removes all mentions.

```json
{"text":"@5511988887777 and @5511977776666, the meeting is at 3 pm.","mentions":["5511988887777","5511977776666"]}
```

It returns HTTP 200 with `{status:"success",data:MessageDTO}` for the updated original message (`id`, `messageId`, `text`, `editedAt`, `revision` and the other fields of the [chat contract](chat/messages.md)). It does not create a new message or change the original time. The change is stored and the chat is notified over WebSocket. An edit that changes neither the text nor the mentions is not sent.

Errors:

- 400: invalid input, or the session is disabled or disconnected.
- 403: the message has another author.
- 404: the session has no message with that ID.
- 409: the content cannot be edited, or the WhatsApp ID is ambiguous because it exists in more than one conversation.
- 502: the edit could not be confirmed as sent.

Do not retry failures automatically; check the history first. A send confirmed by whatsmeow does not guarantee that the recipient or WhatsApp finally accepted the edit.

For the internal UUID and the app, see [editing in the chat](chat/messages.md#text-editing).
In MCP, the same operation is [`edit_message`](mcp.md#editing-messages), in the `session` and `user` presets.

## Reacting to a message

`PUT /api/v1/session/:sessionId/message/:messageId/reaction` reacts to a stored message, received or sent, in a one-to-one chat or a group. `messageId` is its **WhatsApp ID**. The session must be enabled and connected.

```sh
curl -X PUT 'http://localhost:3001/api/v1/session/SESSION_ID/message/WHATSAPP_ID/reaction' \
  -H 'x-api-key: YOUR_API_KEY' \
  -H 'Content-Type: application/json' \
  -d '{"emoji":"👍"}'
```

`emoji` is exactly one emoji. WhatsApp keeps one reaction of each person on a message, so a new one replaces your last one, and `""` removes it. The answer is HTTP 200 with `{status:"success",data:MessageDTO}`, where `reactions` has the current ones. The session's webhooks get [`messages.reaction`](webhook-payloads.md#statuses-reactions-and-receipts) with `fromMe: true`, as for a reaction from the phone.

Errors:

- 400: invalid input, or the session is disabled or disconnected.
- 404: the session has no message with that ID.
- 409: the message takes no reaction, because it was deleted, is a notice of the chat, or is in the announcement group of a community, or the WhatsApp ID exists in more than one conversation.
- 502: WhatsApp did not confirm the reaction. You can send it again.

In MCP, the same operation is [`send_reaction`](mcp.md#reactions).

## Authentication

### App login, my account and user administration

- The server exposes `/api/auth/*` with the app's authentication contract.
- `POST /api/auth/sign-in/email` and `/sign-out`: login with `{email,password}`, and logout that revokes the login in the database. The cookie is HttpOnly, and Secure in production. A login session lasts 24 hours from sign-in; using it does not extend it. There is no cookie cache.
- `GET /api/auth/get-session`: `{session,user}`. `POST /api/auth/update-user` accepts only `name`, `lastName` and `phone`; `POST /api/auth/change-email` takes `{newEmail}`. Names have 1–100 characters; phone numbers have 7–15 digits without `+`. First and last name are separate fields.
- `POST /api/auth/change-password`: `{currentPassword,newPassword,revokeOtherSessions:true}`. The current password is required and the new one has 8–128 characters. The server always revokes the other logins, all of the user's API keys and all [connected apps](#connected-apps). The hash is argon2id, with no extra hashing in the browser.
- Administration: GET `/api/auth/admin/list-users`; POST `/create-user`, `/update-user`, `/set-role`, `/set-user-password` and `/remove-user` under `/api/auth/admin`. The roles are `ADMIN` and `USER`. An administrator's password reset revokes the target's logins, API keys and connected apps.
- The listing uses `limit`, `offset` and role filters. Create takes `{email,password,name,role,data:{lastName,phone}}`; edit takes `{userId,data:{name,lastName,email,phone}}`; role takes `{userId,role}`; password takes `{userId,newPassword}`; removal takes `{userId}`.
- `phone` is optional and accepts `null` when an administrator creates or edits a user; when set, it needs 7–15 digits. Omitting it on an edit keeps the value; `null` removes it. The forms can be saved without a phone number.
- Removal first blocks the user, which stops their logins, API keys and connected apps from the next request and closes an open WebSocket within 15 seconds. It then disconnects WhatsApp, clears media and whatsmeow state, and deletes the user. If it fails after the block, the user stays blocked and the listing shows them with `banned: true`. Sessions already removed stay removed. The one that failed is already disconnected and disabled, and the ones after it stay as they are, connected or not. Repeat the call to finish. If the same session keeps failing, `DELETE /admin/session/:sessionId/remove` removes the others one by one. No route unblocks a user. The database prevents removing, blocking or demoting the last administrator, even with concurrent requests.
- Recovery uses `ADMIN_RESET_PASSWORD=true`, as described in [deployment](deployment.md#administrator-recovery); there is no temporary token endpoint.
- Only these authentication endpoints are exposed. Public sign-up, manual bans, impersonation, password recovery and separate management of login sessions are disabled.

`/account` holds the forms for the user's own account. `/users` is restricted to administrators, both in the navigation and by direct access. The APIs check permissions independently of the app.

```sh
curl -c cookies.txt -X POST 'http://localhost:3001/api/auth/sign-in/email' \
  -H 'Origin: http://localhost:5173' \
  -H 'Content-Type: application/json' \
  -d '{"email":"admin@example.com","password":"REPLACE_THE_PASSWORD"}'
```

The cookie authenticates the user and admin APIs; send a trusted `Origin` on writes. Native authentication writes, including a login without a cookie, reject an explicit `Origin` outside the allowlist. Non-browser clients can log in without `Origin` and without a cookie; that does not lift the origin requirement on writes that carry a cookie. API keys authenticate integrations through `x-api-key` and need no `Origin`. Logging out keeps the API keys; changing or resetting the password revokes all of the user's keys and connected apps. The WebSocket checks access again while it is connected. `X-Realtime-Socket-Id` avoids redundant invalidation at the origin and grants no authorization.

### User API keys

On the **API keys** page (`/api-keys`), reached from the side menu, **New key** creates as many independent keys as you need. The dialog offers 1 hour, 1, 7, 30, 90 or 180 days, 1 year and **No expiration**; 90 days is selected by default. The no-expiration option is explicit and warns that the key stays valid until it is revoked.

Creation goes through name, access and validity. Select global access or pick a session by name. The table shows the scope, the start of the key, creation, expiration, last use and status. "Last used" is the last time the key was accepted for a request or a new WebSocket connection; a WebSocket that stays open does not move it. Each key is revoked separately, after a confirmation, and the others are not affected. The secret appears only at creation; store it safely.

- `POST /api/auth/api-key/create`: `{name, metadata, expiresIn}`. `metadata` is required: `{scope:"global"}` or `{scope:"session",sessionId:"ID"}`. The validity is in seconds, from 3600 to 31536000; `null` or omitted means no expiration. The 90-day default belongs to the app.
- `GET /api/auth/api-key/list`: lists only the logged-in user's keys, without the secrets.
- `POST /api/auth/api-key/delete`: `{keyId}`; revokes one key that belongs to the user.

These endpoints require the login cookie and check ownership. The other account, password and user endpoints also require a real login; a key never simulates a login session. API keys cannot create other keys.

On the application routes, send `x-api-key: YOUR_API_KEY`. Global keys reach every session their owner may access, including future ones, without raising the owner's role. Restricted keys reach only the selected session, cannot create sessions, cannot use global or admin operations, and require the MCP `session` preset. Listings and totals are filtered by scope. The server validates the selection and stores the key's permissions (`{global:["sessions"]}` or `{sessions:["ID"]}`); missing or invalid permissions authorize nothing. Role, blocking and ownership are checked again on each use. The database stores only the hash of the secret.

Each key is limited to **120 checks per minute**, on top of the general limits per IP. Each HTTP or MCP request and each WebSocket connection counts as one; an open WebSocket does not count again. Three routes check the key twice and count as two: `PUT /api/v1/session/{sessionId}`, `DELETE /api/v1/session/{sessionId}/remove` and `GET /api/v1/session/{sessionId}/send-message-history`. An invalid, disabled, expired or revoked key does not authenticate; going over the limit returns 429 (401 on `/mcp` when the headers of the `session` preset are sent). When `x-api-key` is sent and fails, there is no fallback to the cookie. Do not send credentials in the URL.

### Connected apps

ChatGPT and Claude on the web can connect to `/mcp` with a sign-in in place of an API key. See [the steps](mcp.md#chatgpt-and-claude-on-the-web-with-a-sign-in). The person signs in to Zappaz, chooses one of their own WhatsApp sessions and allows the app. The **API keys** page lists the connected apps, with the session, the date and the last use, and disconnects one. This takes effect on the next request of the app.

- The app gets an access token for one hour and a refresh token for 30 days, which it replaces by itself. An app that is not used for 30 days has to be connected again.
- The token works only on `/mcp`, for that session, without the webhook tools. The REST API and the WebSocket refuse it.
- Changing or resetting the password, blocking or removing the user and deleting the session end the connection. Signing out does not.
- `GET /api/auth/oauth/list` and `POST /api/auth/oauth/delete` with `{connectionId}` need the login cookie, like the API key endpoints. `GET /api/auth/oauth/request`, `POST /api/auth/oauth/authorize` and `POST /api/oauth/token` belong to the sign-in. Other clients cannot use it: the server knows only these two apps.

## Webhook secret and headers

Session and global webhooks accept an optional `secret`: a string of 1–2,048 visible ASCII characters, without spaces. When it is set, Zappaz sends `X-Zappaz-Webhook-Secret` with that value. The authorized responses for creation, listing, reading and editing return `secret` with the value or `null`: treat those responses as credentials and keep them out of logs. On an edit, omitting `secret` keeps the current value, a string replaces it and `null` removes it. The secret is stored in the database in recoverable form, because each delivery has to send it; protect access to the database and its backups.

`headers` accepts up to 20 additional headers. The name `X-Zappaz-Webhook-Secret` is reserved, in any letter case, and cannot be given in `headers`. The values of additional headers are returned in configuration responses so that they can be edited: keep them out of logs and restrict access. A retry uses the headers and secret configured at that moment. The receiver should validate the secret before it processes events, and should use HTTPS. This header is not a signature of the body and does not prevent replay by itself.

To check the isolation with real authentication, run `go test -count=1 ./internal/auth/ ./internal/httpapi/`. Each test creates a disposable PostgreSQL database on the local server, with synthetic credentials, and does not connect to WhatsApp. The tests cover specific authorization scenarios and do not replace a security audit.

```sh
curl 'http://localhost:3001/api/v1/session' \
  -H 'x-api-key: YOUR_API_KEY'
```

The app expects an HttpOnly cookie, CORS with credentials and an explicit origin in `Access-Control-Allow-Origin`. How the web app organizes its HTTP clients is in [frontend](frontend.md#authentication).

## Params, query and body

- Sends confirmed by the API or the chat emit `messages.send` to the enabled webhooks subscribed to that event. The `outbound-message.upsert` event is independent and can arrive when WhatsApp reports one of your own messages.
- Params replace `:sessionId` and the like; encode the values in the URL.
- The query goes in the URL; JSON requires `Content-Type: application/json`.
- The reference marks the operations that take no body; do not send an unneeded `{}`.
- `POST /api/v1/session/:sessionId/message/image` takes JSON with `number`, `source` and optional fields such as `caption`, not multipart.

```sh
curl -X POST 'http://localhost:3001/api/v1/session/SESSION_ID/message/image' \
  -H 'x-api-key: YOUR_API_KEY' \
  -H 'Content-Type: application/json' \
  -d '{"number":"5511999999999","source":"https://example.com/photo.jpg","caption":"Product photo"}'
```

A binary upload tied to a conversation has its [own chat media contract](chat/media.md#upload-and-limits).

### Recipients without WhatsApp

A send that WhatsApp did not confirm gets 500 `INTERNAL_SERVER_ERROR` with a `message` that says that it may have arrived. Do not repeat it without checking.

A send to a phone number for which WhatsApp returns no account gets 400 `RECIPIENT_NOT_ON_WHATSAPP`. Nothing was sent or stored, so do not repeat the request automatically. To check a number without sending, use `GET /api/v1/session/:sessionId/is-on-whatsapp/:jid`.

Some Brazilian, Mexican and Argentine mobile numbers have two forms, with and without an extra digit, and WhatsApp may know the account by only one of them. The server drops the digit, and only when that number has no account does it ask for the other form and send to that one. The answer, the webhook and the stored message then have the number that WhatsApp knows, so `remoteJid` can differ from the `number` you sent.

WhatsApp is asked only about a number that the server does not know yet; all sessions share what it learned. A number that it knows and that left WhatsApp later does not return this error.

### Sending a contact

`POST /api/v1/session/:sessionId/message/contact` takes `number` and `contact` with `firstName`, `lastName` and `phoneNumber`; `displayName`, `organization`, `email` and `url` are optional. The server builds a vCard 3.0 in whatsmeow's contact format. Without `displayName`, the `FN` field uses the first and last name, like the envelope's name. Names, organization and email escape backslashes, line breaks, commas and semicolons so that they cannot create extra fields.

The phone number must resolve to a phone number JID (`@s.whatsapp.net`), never a group or a LID. URLs are kept as URIs, but line breaks in them are rejected with HTTP 400. This does not save the contact in the local address book or change contacts in WhatsApp.

### Mentions

The send routes and the MCP tools `send_*_message` accept `mentions`, up to 100 JIDs or phone numbers. WhatsApp highlights a mention only where the text has it, so also write `@` and the part of the JID before its `@` in `message` or `caption`:

```json
{"number":"120363000000000000@g.us","source":"https://example.com/photo.jpg","caption":"Hi @5511988887777, is this the right one?","mentions":["5511988887777@s.whatsapp.net"]}
```

Use the `id` from the group's list of participants, which can also end in `@lid`. A phone number works too, but the server drops a digit from some Brazilian, Mexican and Argentine numbers, as it does for `number`. The `@number` in the text then needs the shorter number, which the answer shows in `mentionedJid`.

The server does not compare `mentions` with the text. Audio, contacts and locations have no caption, but they carry the mentions too. An entry that is not a phone number or the JID of a person or a bot (`@bot`, such as Meta AI) returns 400 `BAD_REQUEST`, and nothing is sent. That includes the JID of a group.

## Text message signature

The session configuration includes `signatureEnabled` (default `false`) and `signatureName` (default `""`). Set the name and turn it on in `config` when you create or update the session; public reads return both fields. Turning it on without a name returns 400. The name is trimmed, accepts up to 100 characters and must fit on one line.

```json
{"config":{"signatureName":"Lucas - Finance","signatureEnabled":true}}
```

`POST /api/v1/session/:sessionId/message/text` and the MCP tool `send_text_message` accept `signMessage?: boolean` and `signatureName?: string` next to the existing text fields:

```json
{"number":"5511999999999","message":"Hello, how can I help you?","signMessage":true,"signatureName":"Lucas - Finance"}
```

Omitted fields inherit the session's values. `signMessage:false` always sends without a signature. `signatureName` overrides only the name and does not turn the signature on by itself; when given, it cannot be blank. Overrides apply to that send only and do not change the configuration. An active signature needs a valid name, also when the payload turns it on.

The text goes out as `*Lucas - Finance:*\nHello, how can I help you?`, with the colon added after the name. The server applies the signature before it sends and stores the message. It does not apply to captions, media or attachments. The [chat composer](chat/messages.md#signature) shares the same configuration.

## Page-based pagination

Used by sessions (`GET /api/v1/session`, `GET /admin/session`), session webhooks and webhook logs. Users use `limit`/`offset`.

```text
First page:  ?page=1&pageSize=20
Second page: ?page=2&pageSize=20
```

```json
{"status":"success","data":[],"page":"1","pageSize":"20","total":0}
```

The defaults are `page=1` and `pageSize=100`. Keep the filters between pages; stop when `page * pageSize >= total`. The response has `page` and `pageSize` as strings.

| Listing | Additional filters |
| --- | --- |
| Sessions | `archived=true`/`false` (default `false`) |
| Logs | `event`, `status` (HTTP status of the destination), `startDate`, `endDate` (ISO 8601) |

Group lists and the aggregated send history do not use the chat cursor. The aggregated history accepts `startDate`, `endDate` and `granularity=day|week|month` (default `day`), not `page` or `cursor`.

Cursor pagination is documented in [contacts](chat/contacts.md#pagination), [conversations](chat/conversations.md#opening-and-listing), [message history](chat/messages.md#history-and-pagination) and [media](chat/media.md#media-listing).

## Downloads, realtime and errors

- `GET /api/v1/session/:sessionId/message/:messageId/media/base64`: returns JSON `{ "status": "success", "data": { "media": "<base64>", "mimeType": "image/jpeg", "fileName": null } }`.
- `GET /api/v1/session/:sessionId/message/:messageId/media/binary`: returns the file's bytes, with `Range` support (200/206; invalid range: 416). Types that are safe to display use their own MIME type; the others are returned as `application/octet-stream` for download.

In both, `messageId` is the WhatsApp ID, not the internal UUID `messageRecordId`. Stored media is reused when available; otherwise it is downloaded from WhatsApp, which needs an enabled and connected session. See [media payloads](webhook-payloads.md#media).

- The chat uses a [binary download scoped by conversation](chat/media.md#persistence-thumbnails-and-downloads).
- Live logs use `logs.subscribe`/`logs.entry` on the `/api/ws` WebSocket. See [realtime](realtime.md#live-logs).
- Errors have the shape `{ "ok": false, "error": { "code": "...", "message": "...", "issues": [] } }`. `issues` is optional and appears on validation errors. The status depends on the operation: 400, 401, 403, 404, 408, 409, 413, 415, 416, 429, 500, 502, 503 or 504. The `/api/auth/*` routes answer their own errors differently: `{ "message": "...", "code": "..." }`. Only 408, 413, 500, a 429 for capacity and the 503 of a failed user removal keep the first shape there.

## Error codes

Decide by `code` or by the HTTP status, never by `message`. The message is in English, for developers, and its wording can change. The app shows its own text for each code, in the user's language.

| Code | Meaning |
| --- | --- |
| `VALIDATION_ERROR` | The input is invalid; `issues[].path` names the field |
| `BAD_REQUEST`, `CONFLICT`, `NOT_FOUND` | Any other rejected request, conflict or missing item |
| `ROUTE_NOT_FOUND` | No route has this path and method |
| `UNAUTHORIZED`, `FORBIDDEN`, `UNTRUSTED_ORIGIN` | No valid access, no permission, or a browser request from an address that is not in the allowed origins |
| `RATE_LIMITED` | Too many requests, or the server is at capacity |
| `PAYLOAD_TOO_LARGE`, `REQUEST_TIMEOUT`, `UNSUPPORTED_MEDIA_TYPE`, `RANGE_NOT_SATISFIABLE` | The body or the requested byte range was refused |
| `SESSION_NOT_FOUND`, `SESSION_NOT_ENABLED`, `SESSION_NOT_CONNECTED`, `SESSION_ALREADY_CONNECTED`, `SESSION_LIMIT_REACHED` | State of the WhatsApp session, or the limit per user |
| `CONVERSATION_NOT_FOUND`, `CONVERSATION_EMPTY`, `CONTACT_NOT_FOUND`, `CONTACT_PHONE_TAKEN`, `CONTACT_IDENTITY_CONFLICT`, `LABEL_NOT_FOUND`, `QUICK_MESSAGE_NOT_FOUND`, `QUICK_COMMAND_TAKEN` | Chat records |
| `MESSAGE_NOT_FOUND`, `AMBIGUOUS_MESSAGE_ID`, `MESSAGE_NOT_EDITABLE`, `MESSAGE_EDIT_FAILED`, `SIGNATURE_NAME_REQUIRED` | Messages |
| `RECIPIENT_NOT_ON_WHATSAPP` | WhatsApp returned no account for this phone number, so nothing was sent. Also for a group invite, a block and an unblock |
| `PHONE_NOT_RESPONDING` | The phone did not answer a request for [older messages](chat/messages.md#older-messages-from-the-phone) in 30 seconds (504) |
| `MEDIA_UNAVAILABLE`, `PROFILE_PICTURE_UNAVAILABLE`, `STORAGE_UNAVAILABLE` | Media and storage |
| `SESSION_LOGGING_OUT` | A connect came while the session was being logged out, and its messages and media were not deleted within 30 seconds. It answers 503. Repeat the call |
| `SERVER_STARTING` | During a deployment, the old server still runs the sessions. Creating, changing, connecting, logging out, archiving or deleting a session waits up to 30 seconds for it to stop, then answers 503. Repeat the call |
| `WEBHOOK_NOT_FOUND`, `WEBHOOK_LOG_NOT_FOUND`, `WEBHOOK_LIMIT_REACHED` | Webhooks |
| `USER_NOT_FOUND`, `USER_ALREADY_EXISTS_USE_ANOTHER_EMAIL`, `LAST_ADMIN`, `SELF_DELETE`, `INVALID_EMAIL`, `INVALID_EMAIL_OR_PASSWORD`, `INVALID_PASSWORD`, `BANNED_USER`, `KEY_NOT_FOUND` | Accounts and API keys, in `/api/auth/*` |
| `OAUTH_APP_UNKNOWN`, `OAUTH_CONNECTION_NOT_FOUND` | [Connected apps](#connected-apps), in `/api/auth/oauth/*` |
| `AI_…` | [AI providers](ai-providers.md#errors) and [chat translation](chat/translation.md), in `/api/ai/*` |
| `INTERNAL_SERVER_ERROR` | The server failed |

`SESSION_NOT_FOUND` is a 401 when the session in the path does not exist, so that answer looks like a lack of access. A code can be added for a case that has a general one today; the status then stays the same, unless it was a 500.

## History sync

The session setting `syncFullHistory` defaults to `false` and can be changed in the session details, under **Session settings** (**Sync history**). Explicit values are respected; a change applies at once and does not make WhatsApp send the history again. Batches that are still waiting when you turn it off are not imported, and turning it on again does not bring them back. Progress and diagnosis are in [chat sync](chat/realtime.md#history-sync). WhatsApp decides how far back that history goes. Messages before it can be fetched [one conversation at a time](chat/messages.md#older-messages-from-the-phone), also while the setting is off.

## Permanent session deletion

`DELETE /api/v1/session/:sessionId/remove` ends and deletes the session with its related data, whatsmeow credentials, logs and media. The owner can call it, whether `USER` or `ADMIN`, and **Delete session** in the app uses it. `DELETE /admin/session/:sessionId/remove` does the same for administrators.

Deletion removes the session's whole media folder or prefix, an empty local root, orphans and media from conversations deleted earlier, even with media persistence turned off. The session is disabled first. A storage failure returns `STORAGE_UNAVAILABLE` (503) and keeps the session disabled, with its metadata, so that you can repeat the call; files already removed are not restored. The same applies when the request ends before the deletion does. Success also removes the cleanup records. It does not delete conversations in WhatsApp.

`PUT /api/v1/session/:sessionId/logout` unlinks WhatsApp and clears credentials, messages, thumbnails and the media folder or prefix, and keeps the session record and the local contacts. It also keeps the IDs of the deleted messages, without their content: a message that comes back with the [history sync](#history-sync) after the next login gets the same `messageRecordId` and media ID again. The kept IDs go with the conversation, or `MESSAGE_RETENTION_DAYS` after the logout. It accepts a disconnected session, so that you can repeat it after a failure. Without a connection, which includes a session that is still waiting to connect after a restart, it clears the credentials but cannot unlink the device: remove it on the phone under **Linked devices**. These also log out and do the same cleanup:

- a `loggedOut` reported by WhatsApp;
- disabling the session (`enabled: false`);
- archiving the session, connected or not.

Archiving returns an error when the credentials, messages or media could not be cleared (503 `STORAGE_UNAVAILABLE` for the media). The session is then logged out but not archived, so that you can repeat the call. Only a connected device can be unlinked: when WhatsApp cannot be reached, the archive still succeeds, and the device stays under **Linked devices** on the phone until you remove it there. Its credentials are gone, so it can no longer connect.

Other disconnections, WhatsApp locks and bans, network failures, restarts and the QR code limit keep messages and media.

Technical details of the locks and the cleanup are in [backend](backend.md#cleanup-on-logout-and-session-deletion).

## External URL safety

Webhooks, retries, media URLs to send and pictures use the protected transport: only HTTP/HTTPS without credentials, and only public destinations. Private and reserved networks, and DNS names with any non-public answer, are rejected at connection time. Redirects are not followed and environment proxies are ignored. Internal destinations are not supported. Media URLs to send are downloaded once, through the protected transport; link previews use it too and do not download external images. The limits are 15 seconds in total per request and a media response capped by `MEDIA_MAX_FILE_SIZE_MB` (default 25 MiB; preview HTML stays at 1 MiB). Base64 sources follow the same limit, counted in decoded bytes. Fetching [received media](chat/media.md#persistence-thumbnails-and-downloads) uses whatsmeow's official download, not the outbound HTTP transport; that guide lists the security limits of that flow.

HTTP and MCP bodies have a global cap derived from `MEDIA_MAX_FILE_SIZE_MB`: `4 × ceil(limitInBytes / 3) + 1 MiB`, for base64 expansion and metadata. Authentication and chat routes can have lower limits. Other limits:

- Pagination: 1–100 items and up to 10,000 pages.
- Quotas: 20 sessions per user (set by [`SESSION_QUOTA_PER_USER`](environment.md#sessions-per-user)), 100 webhooks per user, 20 webhooks per session and 50 global webhooks.
- Outbound capacity: 16 simultaneous requests per process, without a queue; more than that returns a limit error. Webhook deliveries use a separate pool of 16, and wait for a free slot. Each webhook has an ordered queue of up to 1,000 events; events beyond that are dropped with a warning in the log.
- Webhook responses are capped at 64 KiB, and the logs do not store the response body.
- Mentions: 100. Delay: 0–10,000 ms. Text: 65,536 characters (4,096 when sending through the chat routes). Caption: 4,096.
- Headers: 20 values of up to 2,048 characters, which cannot override transport headers.

The proxy may provide `x-real-ip` only when `TRUST_PROXY` is on, and untrusted clients must not be able to reach the backend directly.

The global protection does not buffer the body before the route authenticates: it is read on demand, and the real bytes are checked even when `Content-Length` is missing or too low. A process has up to four simultaneous body readers, without a queue, and a total deadline of 15 seconds from the first read. The cap for `/api/auth/*` and `/api/ai/*` is 16 KiB. A body that is too large returns `413`, exhausted reading capacity returns `429` and an exceeded reading deadline returns `408` (`REQUEST_TIMEOUT`) and closes the connection. The rest of a body that is refused early is awaited for 15 seconds at most. The reading deadline is not a general timeout for the operation. In MCP, send one message per POST; batch arrays are rejected before any tool runs.

HTTP and MCP session responses use an explicit public projection, without tokens, secrets or whatsmeow credentials.

Integrations authenticate with API keys. Only ChatGPT and Claude on the web can also [sign in](#connected-apps), and only to `/mcp`. Create and revoke keys on the API keys page. HTTP and MCP check a key again on the next request; the WebSocket checks it again within 15 seconds. Changing or resetting the password revokes the keys, blocking a user stops authorization, and removing the account removes its keys. Keys without an explicit scope must be recreated; they do not get global access by default.
