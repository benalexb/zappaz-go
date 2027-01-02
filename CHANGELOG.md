# Changelog

Every pull request that changes behaviour adds a line under **Unreleased**, with its number. The version is chosen at the release: **Unreleased** is then renamed to that version and a new empty one goes above it. The version of a build is the release tag, so `web/package.json` is not bumped. While the version is 0.x, a minor version can break the API, the webhooks and the MCP tools.

## Unreleased

### Added

- Type `:` and a name in a message, a caption or an edit to insert an emoji: `:smile` opens a list, and `:tada:` becomes 🎉 at once. The names work in the language of the interface and in English. See [emojis by name](docs/chat/messages.md#emojis-by-name). (#177)

### Fixed

- After you choose a member from the `@` list, letters typed at once no longer end up in the wrong place. (#177)
- Holding Enter a little too long while choosing a member in the edit field no longer saves the edit. (#177)
- On a phone, the list of members in the edit field is no longer cut off at the top. (#177)

## v0.4.0 (2026-12-30)

### Upgrading

- For the translation and the voice messages, a proxy in front of the server needs a read timeout of several minutes on some paths. See [production](docs/deployment.md#production). (#154, #162, #163, #165)
- Without the Docker image, install `poppler-utils` and `poppler-data` on the server, so that MCP can read PDF files. (#145)
- A change of `CLIENT_SECRET` now also makes the stored keys of the AI providers unreadable. Each user then enters them again, or connects again with the OpenRouter button. See [the stored key](docs/ai-providers.md#the-stored-key). (#144)

### Added

- MCP tool `create_media_download`: a link to the file of a message, for 5 minutes and 3 downloads and without an API key, so that an agent can save a PDF, a video or a voice message. See [downloading a file](docs/mcp.md#downloading-a-file). (#145)
- `get_message_media` returns the text and the number of pages of a PDF. See [opening photos and files](docs/mcp.md#opening-photos-and-files). (#145)
- MCP tool `create_media_upload`: a one-time link to upload a file from the agent's own machine. The tools that send an image, a video, an audio or a document take it as `source`, so an agent no longer has to write the base64 of the file. See [sending a local file](docs/mcp.md#sending-a-local-file). (#146)
- **AI providers** on the Account page: connect OpenRouter, OpenAI, Anthropic or another service with an OpenAI-compatible API with your own key, and test it. Only public addresses work, so a model on a local network does not. See [AI providers](docs/ai-providers.md). (#144)
- **Connect with OpenRouter** on the Account page connects an OpenRouter account without copying a key. See [OpenRouter with one button](docs/ai-providers.md#openrouter-with-one-button). (#161)
- Translation of received messages in the chat, with the AI provider that you connected. It is off until you turn it on in a chat, and you can read in any language, also one that you describe in your own words. Captions are not translated. See [chat translation](docs/chat/translation.md). (#154)
- Translation of what you write in the chat. You see the translation before it is sent, and you can edit it or go back to what you typed. Zappaz can suggest the language from the received messages. It is off until you turn it on in a chat. See [messages that the person writes](docs/chat/translation.md#messages-that-the-person-writes). (#162)
- **Transcribe** on a voice message in the chat turns it into text, with your own AI provider and only when you ask for it. With the translation on, you read it in your language. Connections to OpenRouter and OpenAI that you already have can do it at once; Anthropic has no model for it. See [voice messages](docs/chat/translation.md#voice-messages). (#163)
- MCP tool `transcribe_voice_message`: what is said in a voice message, as text, through the AI provider that you chose for voice messages. It charges you once per message, and without one nothing changes. See [reading a voice message](docs/mcp.md#reading-a-voice-message). (#165)

### Changed

- When WhatsApp does not confirm a message that was sent, the text of the error says that it may have arrived. The status and the code are the same as before. (#146)
- With media storage on, the client gets a file from WhatsApp at once and no longer waits until its copy is stored. (#156)

### Fixed

- An Ogg file with Opus that is sent as base64 gets the type `audio/ogg; codecs=opus`, which WhatsApp needs to show a voice note. (#146)
- A client that stopped in the middle of a request body kept one of the four places for reading bodies until it closed the connection. Such a request now ends with `408` after 15 seconds, as documented. One that is refused before its body arrived also gets its answer within 15 seconds. (#146)
- A connect that comes while a logged-out session is still being cleaned up, as right after the `logged_out` webhook, waits and returns the QR code. It answered 200 without a code after 30 seconds. If the cleanup takes longer than 30 seconds, it answers 503 `SESSION_LOGGING_OUT`. (#152)
- A session whose connection WhatsApp refuses after a restart, for example with HTTP 403 or 429, connects again by itself after a growing pause, up to 10 times. It stayed disconnected until someone pressed **Connect**. (#153)
- When a script of the web app does not load, on a bad connection or after an update, the page shows a message and a **Reload** button, and the rest of the app still works. The whole app went blank before. (#159)
- With S3 storage, a file that takes more than 60 seconds to download is no longer cut off, and one download needs one request to S3 instead of one for each 32 KB. (#149)
- When two clients download the same file from WhatsApp and one disconnects, the other no longer gets "Media is no longer available". (#149)
- A file no longer stays marked as `pending` when the client leaves while it is being stored. (#149)
- A crafted text message no longer breaks the chat for everybody who opens it. (#160)
- With S3 storage, a file that takes more than 60 seconds to upload is now saved. Listing and deleting many files are no longer cut off after 60 seconds either. (#156)
- With S3 storage on AWS and no `S3_ENDPOINT`, removing or logging out a session no longer fails with "Could not remove all the media of the session". (#156)
- In browsers with WebKit, the engine of Safari, a reload brings the web app back after a script failed on a bad connection. Before, only a new window did. The first visit on a slow connection takes up to a second longer. (#164)
- The image editor can be closed while it loads, with **Back** or Escape, and the chosen files stay. (#164)
- When the PDF reader itself does not load, the message no longer says that the PDF may be damaged. After a first visit, the reader is also stored in the browser like the rest of the app. (#164)
- PDFs open in browsers older than Safari 26.2, Chrome 145 and Firefox 144 too. None opened there, and the message asked for a reload that did not help. The minimum is now Safari 17.4, Chrome 125 or Firefox 122. (#167)

## v0.3.0 (2026-12-29)

### Upgrading

- For the sign-in of ChatGPT and Claude, a proxy in front of the server must pass the paths under `/.well-known/` unchanged and keep the `WWW-Authenticate` header. See [production](docs/deployment.md#production). (#133)

### Added

- An API key restricted to one session works on `/mcp` by itself, without the `x-zappaz-*` headers. Claude on the web can connect with it. See [the steps](docs/mcp.md#claude-web-and-desktop-with-a-remote-connector). (#130)
- MCP tools `list_conversations` and `list_messages`: an agent can find a chat, one-to-one or group, and read it. See [reading chats](docs/mcp.md#reading-chats). (#131)
- MCP tool `search_messages`: finds a text in all chats or in one, without looking at case or accents. See [searching messages](docs/mcp.md#searching-messages). (#132)
- MCP tool `get_message_media`: shows the photo or sticker of a message, and returns the content of a text file. See [opening photos and files](docs/mcp.md#opening-photos-and-files). (#132)
- MCP tools `fetch_older_messages`, `mark_conversation`, `list_labels`, `set_conversation_labels`, `list_contacts` and `save_contact`, and the filter `labelId` in `list_conversations`. See [read state, labels and contacts](docs/mcp.md#read-state-labels-and-contacts). (#132)
- Emoji reactions: `PUT /api/v1/session/{sessionId}/message/{messageId}/reaction` and the MCP tool `send_reaction`. See [reacting to a message](docs/api.md#reacting-to-a-message). (#132)
- ChatGPT and Claude on the web can connect to `/mcp` with a sign-in, for one WhatsApp session and without an API key. The API keys page lists the connected apps and disconnects them. See [the steps](docs/mcp.md#chatgpt-and-claude-on-the-web-with-a-sign-in). (#133)

### Changed

- `/mcp` answers 401 instead of 400 to a request without any credentials or `x-zappaz-*` header, also when it has a cookie. Requests with an API key get the same answers as before. (#133)

## v0.2.0 (2026-12-28)

### Upgrading

- **From v0.1.0, stop the running container before you deploy.** v0.1.0 does not take part in the new handover between two servers. See [redeploying](docs/deployment.md#redeploying). (#106)
- `DATABASE_URL` needs a direct connection or a pooler in session mode. A pooler in transaction mode no longer works. (#106)
- During a deployment, a change of a session can answer 503 `SERVER_STARTING`. Repeat the call. (#106)
- The webhook `messaging-history.set` can also arrive while history sync is off, with the `syncType` `ON_DEMAND`, after somebody asks for older messages. (#112)

### Added

- Older messages from the phone, 50 at a time: a button at the top of a chat and `POST /api/v1/session/{sessionId}/conversations/{conversationId}/messages/older`. See [the guide](docs/chat/messages.md#older-messages-from-the-phone). (#112)
- The details of the click-to-WhatsApp ad that a message came from, in `ad`, in webhooks and in the API. See [the contract](docs/webhook-payloads.md#click-to-whatsapp-ads). (#110)

### Changed

- A message that the history sync brings back after a logout keeps its old `messageRecordId` and media ID, so saved links work again. This does not cover logouts from before this version. (#111)
- The history sync setting says that WhatsApp sends the history only when the device is linked, and how to import it for a linked session. (#107)
- The image has Alpine 3.25 and ffmpeg 9.1. (#103)

### Fixed

- Sessions no longer show as disconnected after a redeploy that starts the new server before it stops the old one. (#106)
- Group messages that arrive with a sender key are stored with their content, not as `unknown`, and send one webhook instead of two. Messages already stored as `unknown` are not repaired. (#109)
- An attachment that came without a download path is requested from the phone again. (#112)
