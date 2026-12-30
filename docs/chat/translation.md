# Chat translation

[← Chat](README.md)

A person can read the messages of a chat in their own language, and write in it while the other person gets their language. They can also turn a voice message into text, and read that in their language. The translation comes from the [AI provider](../ai-providers.md) that they connected with their own key, and the provider charges them for it. It is part of [#136](https://github.com/benalexb/zappaz-go/issues/136).

## In the interface

The button with the languages icon, at the top of a chat, opens the settings of this chat:

- **Translate what I write** and **Translate received messages** are off until the person turns them on, in each chat. Without a provider that is chosen for translation, the switches do not work and a link leads to **My account**.
- **Language to read in** is for the received messages. It is the language of the interface unless the person picks another one. They can pick from the list, or describe a language in their own words, such as "paraguayan spanish", in up to 100 characters.

They belong to one Zappaz account and one chat. Other people who use the same WhatsApp session have their own.

### Received messages

Translated are:

- the latest 20 received messages each time the chat opens, and new ones while it is open. A closed chat is not translated.
- 20 earlier ones for each click on **Translate earlier messages**, which appears above the first translated message.

Only received text messages are translated, in private chats and in groups, and [voice messages](#voice-messages) that the person has transcribed. Captions, documents, polls, messages with buttons and messages that the person sent stay as they are. So does a message without words, such as an emoji or a link alone, and it is not sent to the provider.

A bubble shows the original until the translation is there. Then it shows the translation, with **Show original** under it. A message that the reader can already read has no mark. Mentions, links and WhatsApp formatting work as in the original, and **Copy** copies the text that the bubble shows. The conversation list, quotes and the search keep the original.

When a translation fails, the original stays, the line under it says **Not translated**, and one notice says why. **Try again** repeats the message, and the others that failed. Nothing is repeated without a click, except that messages that failed are asked for again when the person leaves the chat page and comes back. A message with more than 12,000 characters is not translated.

### Messages that the person writes

With **Translate what I write** on, a line above the message box says **Sending in …** and opens the choice of the language. When the switch is turned on in a private chat without a language, Zappaz asks the provider once in which language the latest received messages are, and stores the answer as the choice. **Suggest from the received messages**, in the list, asks again. In a group, or when the messages show no language, the person picks one. It can be their own words, such as "paraguayan spanish".

1. Enter, or the button that now has the languages icon, translates the draft. Nothing is sent.
2. The translation takes the place of the draft, with what the person typed above it. It can be edited.
3. Enter sends it. For half a second after the translation appears, and as long as Enter is pressed again and again, it does nothing, because nobody can have read the text. **Back to what you typed**, next to the preview, brings back the typed text instead.

A text that is already in the language stays as it is, and the line above the message box says so. An edit then needs a new look by the provider. So does a translation of which less than a third of the words is left: **Send message** then becomes **Translate** again. A draft without words, such as an emoji or a link alone, is sent at once.

- **Holding Enter down** does not send: each press does one step.
- **While the provider works,** the text cannot be changed. **Cancel** ends the wait, and the draft stays as it was typed.
- **When the translation fails,** nothing is sent and the draft stays. The message box says why.
- **While the settings of the chat are not known,** nothing is sent, because it could go out in the wrong language. That is so while a change of the switch is being stored, and when the server does not answer. It can also happen to people who never turned the translation on, because Zappaz cannot tell. After 2 seconds or a failure, a line says so, and **Send without translation** ends the wait. Zappaz asks again every 10 seconds.
- **Another language, or turning the switch off,** brings back what the person typed, also when it happened in another tab. While a translation is shown, the choice of the language is behind **Back to what you typed**.
- **The limit of 4096 characters** applies to the text that is typed and to the translation. A longer translation has to be shortened before it can be sent.
- **A preview survives a reload** of the page, as the [draft](messages.md) does, in the `sessionStorage` of the tab. Both are deleted when the person signs out, and when another person uses the chat in the same tab.
- The [signature](messages.md) is added by the server and is not translated. Captions, voice messages, edits of a sent message, the REST API and the MCP server do not translate.

Under a message that was sent as a translation, the person sees **Translated** and **Show what I typed**. Only the account that typed it sees this, in all of its tabs. The other person, and other people in the session, see only the text that was sent.

### Voice messages

Every voice message and audio file of a chat has the button **Transcribe**, whether it was received or sent, and also when the translation is off. Nothing is transcribed without a click, or a request of an agent that the person connected through [MCP](../mcp.md#reading-a-voice-message). The text then appears under the player as **Transcript**, and **Copy** copies it. WhatsApp's own transcripts cannot be used: they are made on the phone, and no other program gets them.

- **It needs a provider that is chosen for voice messages** in **My account**. It can be another one than for translation, because Anthropic has no model for this. Without one, the message says so and links to the page.
- **With Translate received messages on,** the transcript is translated like a text message, with **Show original** under it. That includes the voice messages that the person sent, because they asked for the text, and at first also a message that is older than the translated ones. After a reload, that one counts as an earlier message. A transcript of more than 12,000 characters, about 12 minutes of speech, is not translated, as any other text.
- **Up to 2 are transcribed at once,** and the others wait in the tab. The person can go on, and also open another chat. When they leave the chat page, the ones that have started are still finished, and their text is there when the person comes back. The ones that waited have to be asked for again.
- **A recording can have up to 15 minutes.** A longer one answers that it is too long.
- **A recording without speech** says that no speech was found. Models can also invent words in silence or noise, and get names and numbers wrong, so listen to the recording when it matters.
- **When it fails,** the message says why. **Try again** asks once more when that can help: not for a recording that is too long, too large or not readable. Nothing is repeated without a click.
- The file has to be available, as for playing it: Zappaz has it, or WhatsApp still does.

Only the account that asked sees the transcript, in all of its tabs. The conversation list, quotes and the search do not have it. Over [MCP](../mcp.md#reading-a-voice-message), an agent of that account gets it when it asks for that message.

## What the provider gets

The provider gets the text of the messages, the language to read in and the instructions. It does not get names, phone numbers or the name of the chat, unless they are in a text. Mentions are in the text as numbers.

Several messages go in one request, and messages of different people never go together. When WhatsApp does not say who wrote a message, it goes alone. The text of a message is given to the model as data and not as instructions, but a model can still be talked into something by a message. That is why the answer is checked:

- the messages of one person can only change the translations of that person;
- a translation that lost a link or a mention, or that has a new one, is thrown away, and the message counts as failed;
- so is one that is much longer than the message: more than ten times its length plus 200 characters;
- a link with text right behind it, as in Chinese, Japanese or Korean, gets a space there, because the text would otherwise become a part of the link;
- the text is shown as a message is, and does nothing else.

A translation can be wrong. **Show original** is the only way to be sure.

For a message that the person writes, the provider gets that text, the language to send in and the instructions. Chosen mentions are numbers in it, so the provider does not get the names. In the translation, a mention gets a space to the letters next to it, as in `@Ana さん`, because WhatsApp could not tell the name from them. It gets no other message of the chat: the other person could write one that changes what this person says. The answer is checked in the same way, and the person reads it before it is sent.

To suggest a language, the provider gets the latest 10 received messages with text, up to 1,000 characters of each. Only a language tag is accepted as the answer.

For a voice message, the provider that is chosen for them gets the recording. The server first converts it to a small MP3 file, always the same kind, because the providers do not agree on the formats that they take. The name of the file and its metadata are not sent. The text that comes back is shown as a message is. When it is translated, the provider for translation gets it like any other text.

## Storage

A translation is stored for the message, the Zappaz account and the language, so opening the chat again costs nothing. It is deleted with the message, the chat, the session and the account, and when the message is edited or deleted. An open chat then asks for the new text. Changing the provider or its model does not repeat what is stored.

What a person typed for a translated message is stored too, for that message and that account, after the message was sent. It is deleted at the same times as a translation. When it cannot be stored, a notice says so and the message is still sent. For a message that WhatsApp confirms late, it is stored when the message appears in the open chat, unless the page was closed in the meantime. Drafts and their translations are not stored on the server.

The text of a voice message is stored for that message and that account, so it is paid for once. It is deleted with the message, the chat, the session and the account. The converted recording is deleted as soon as the provider has answered.

Translations and transcripts are not shared between accounts, also not in the same session: each person pays for their own, and nobody reads what the provider of somebody else wrote.

## Routes

For the web interface only, like the [connections](../ai-providers.md#routes): they need the login cookie and access to the session, and an API key gets 403. The body limit is 16 KiB. A chat that the interface does not list answers `CONVERSATION_NOT_FOUND`.

| Route | Body | Answer |
| --- | --- | --- |
| `GET /api/ai/session/{sessionId}/conversations/{conversationId}/settings` | | the settings |
| `PATCH /api/ai/session/{sessionId}/conversations/{conversationId}/settings` | any of `translateIncoming`, `readingLanguage`, `translateOutgoing` and `writingLanguage` | the settings |
| `POST /api/ai/session/{sessionId}/conversations/{conversationId}/translations` | `language`, and `messageIds` with up to 20 message UUIDs | the translations and the failures |
| `POST /api/ai/session/{sessionId}/conversations/{conversationId}/draft` | `language`, and `text` with up to 4096 characters | `text`: the translation, or `null` when the text can be sent as it is |
| `POST /api/ai/session/{sessionId}/conversations/{conversationId}/suggested-language` | | `language`: a tag, or `null` when the messages show none |
| `POST /api/ai/session/{sessionId}/conversations/{conversationId}/originals` | `messageIds` with up to 100 message UUIDs | a list of `messageId`, `sent` and `text`, for the messages that have an original |
| `PUT /api/ai/session/{sessionId}/conversations/{conversationId}/originals/{messageId}` | `text` with up to 4096 characters | the original, as in the list |
| `POST /api/ai/session/{sessionId}/conversations/{conversationId}/transcripts` | `messageIds` with up to 100 message UUIDs | a list of `messageId` and `text`, for the messages that have a transcript |
| `POST /api/ai/session/{sessionId}/conversations/{conversationId}/transcripts/{messageId}` | | the transcript, as in the list. It is made now if there is none |

```json
{ "translateIncoming": true, "readingLanguage": null, "translateOutgoing": true, "writingLanguage": "es-PY", "hasOriginals": true, "hasTranscripts": false }
```

`readingLanguage` is `null` for the language of the interface, which the browser knows and the server does not. That is why `language` is in the body of each request: a language tag, or the words of the person. `writingLanguage` is `null` until one is chosen. `hasOriginals` tells whether this account typed something else for any message of the chat, so that a tab does not ask for nothing, and `hasTranscripts` tells the same about voice messages. Neither can be set.

`/draft` and `/suggested-language` send nothing to WhatsApp. They answer with the [errors of a provider](../ai-providers.md#errors) and their status, within about a minute. They do not wait behind the received messages: they count with the tests of connections, up to 4 at once for an account, and answer `AI_BUSY` after that. A translation that lost a link or a mention answers `AI_UNAVAILABLE`.

`PUT …/originals/{messageId}` answers `MESSAGE_NOT_FOUND` for a message that is not a sent text of the chat, or that was edited after it was sent. In the list, `text` is what the person typed and `sent` is the text of the message.

`POST …/transcripts/{messageId}` answers with an empty `text` when nobody speaks. It can take minutes, because it waits for its turn, the file and the provider. One account has 2 of them running, and the others wait. With 20 of them, the next one answers `AI_BUSY`. What was asked for goes on when the browser leaves, unless the account is blocked or loses the session before its turn, and two tabs that ask for the same message cause one request.

Besides the [errors of a provider](../ai-providers.md#errors), it answers `MESSAGE_NOT_FOUND` for a message without a recording, `AI_NO_TRANSCRIPTION`, `AI_AUDIO_TOO_LONG`, and the errors of [the file](media.md), such as `MEDIA_UNAVAILABLE`. `UNSUPPORTED_MEDIA_TYPE` means that the file is not a recording that the server can read, and `RATE_LIMITED` that the server has too much to convert at the moment. A text of more than 50,000 characters counts as an answer that cannot be used.

The answer of `/translations`:

```json
{
  "translations": [
    { "messageId": "00000000-0000-4000-8000-000000000001", "source": "¿Cómo estás?", "text": "How are you?" },
    { "messageId": "00000000-0000-4000-8000-000000000002", "source": "Okay!", "text": null }
  ],
  "failures": [
    { "messageId": "00000000-0000-4000-8000-000000000003", "code": "AI_NO_CREDIT" }
  ]
}
```

- `source` is the text that was translated, because the message can be edited in the meantime. `text` is `null` when the reader can read the message as it is.
- `code` is one of the [errors of a provider](../ai-providers.md#errors). The status is 200 also when all messages failed.
- A message that is neither a received text nor a voice message with a transcript is in neither list.

This answer can take minutes, because it waits for all messages. The tabs get each finished group earlier, over the WebSocket. One account has up to 3 translation requests at the provider at once, and the others wait. When the person leaves the chat, requests that are at the provider go on and are stored, because they are paid, and the others are not sent. After a failure that the other messages would meet too, such as a refused key, the requests that wait are not sent either. An answer that cannot be used, or a refusal that can be about the text, stops nothing, and no answer within a minute only when it happens for two people: one person must not be able to end the translation of a whole group.

A tab sends up to 2 of these requests at once, with up to 20 messages each and the newest first. New messages wait until one has ended and then go together. Only a click on **Try again** does not wait. Over HTTP/1.1, a browser has only six connections to a server, and with more of them in use, sending a message would have to wait.

Two tabs that ask for the same message at the same time cause one request.

## Realtime

These events use the [envelope of the chat](realtime.md). Only the tabs of the same Zappaz account that show the session get them, and integrations never do.

| Event | `data` |
| --- | --- |
| `chat.translation.updated` | `conversationId`, `language` and `translations`, as in the answer above |
| `chat.translation.settings` | `conversationId` and `settings` |
| `chat.translation.original` | `conversationId` and `original`, as in the list of originals |
| `chat.translation.transcript` | `conversationId` and `transcript`, as in the list of transcripts |

There is no event for a deleted translation, original or transcript: `chat.message.upserted` brings the changed message.

## Code

The server part is in `internal/ai` (`translate.go`, `outgoing.go`, `transcribe.go`, `prompt.go`, `flights.go`), and `internal/media/speech.go` converts a recording. In the web app, `web/src/atoms/chat-translation.ts` decides what to ask for. Next to it, `chat-writing.ts` has the translation of the draft and the originals, `chat-transcripts.ts` the voice messages, and `chat-stored.ts` loads what the server already has. The components are `translation-menu.tsx`, `use-draft-translation.tsx`, `language-list.tsx`, `messages/message-translation.tsx` and `messages/message-transcript.tsx` in `web/src/components/chat/`.
