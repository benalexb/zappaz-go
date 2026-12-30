# Chat translation

[← Chat](README.md)

A person can read the messages of a chat in their own language. The translation comes from the [AI provider](../ai-providers.md) that they connected with their own key, and the provider charges them for it. It is part of [#136](https://github.com/benalexb/zappaz-go/issues/136); writing in the language of the other person is not there yet.

## In the interface

The button with the languages icon, at the top of a chat, opens the settings of this chat:

- **Translate received messages** is off until the person turns it on, in each chat. Without a provider that is chosen for translation, the switch does not work and a link leads to **My account**.
- **Language to read in** is the language of the interface unless the person picks another one. They can pick from the list, or describe a language in their own words, such as "paraguayan spanish", in up to 100 characters.

Both belong to one Zappaz account and one chat. Other people who use the same WhatsApp session have their own.

Translated are:

- the latest 20 received messages each time the chat opens, and new ones while it is open. A closed chat is not translated.
- 20 earlier ones for each click on **Translate earlier messages**, which appears above the first translated message.

Only received text messages are translated, in private chats and in groups. Captions, voice messages, documents, polls, messages with buttons and messages that the person sent stay as they are. So does a message without words, such as an emoji or a link alone, and it is not sent to the provider.

A bubble shows the original until the translation is there. Then it shows the translation, with **Show original** under it. A message that the reader can already read has no mark. Mentions, links and WhatsApp formatting work as in the original, and **Copy** copies the text that the bubble shows. The conversation list, quotes and the search keep the original.

When a translation fails, the original stays, the line under it says **Not translated**, and one notice says why. **Try again** repeats the message, and the others that failed. Nothing is repeated without a click, except that messages that failed are asked for again when the person leaves the chat page and comes back. A message with more than 12,000 characters is not translated.

## What the provider gets

The provider gets the text of the messages, the language to read in and the instructions. It does not get names, phone numbers or the name of the chat, unless they are in a text. Mentions are in the text as numbers.

Several messages go in one request, and messages of different people never go together. When WhatsApp does not say who wrote a message, it goes alone. The text of a message is given to the model as data and not as instructions, but a model can still be talked into something by a message. That is why the answer is checked:

- the messages of one person can only change the translations of that person;
- a translation that lost a link or a mention, or that has a new one, is thrown away, and the message counts as failed;
- so is one that is much longer than the message: more than ten times its length plus 200 characters;
- a link with text right behind it, as in Chinese, Japanese or Korean, gets a space there, because the text would otherwise become a part of the link;
- the text is shown as a message is, and does nothing else.

A translation can be wrong. **Show original** is the only way to be sure.

## Storage

A translation is stored for the message, the Zappaz account and the language, so opening the chat again costs nothing. It is deleted with the message, the chat, the session and the account, and when the message is edited or deleted. An open chat then asks for the new text. Changing the provider or its model does not repeat what is stored.

Translations are not shared between accounts, also not in the same session: each person pays for their own, and nobody reads what the provider of somebody else wrote.

## Routes

For the web interface only, like the [connections](../ai-providers.md#routes): they need the login cookie and access to the session, and an API key gets 403. The body limit is 16 KiB. A chat that the interface does not list answers `CONVERSATION_NOT_FOUND`.

| Route | Body | Answer |
| --- | --- | --- |
| `GET /api/ai/session/{sessionId}/conversations/{conversationId}/settings` | | the settings |
| `PATCH /api/ai/session/{sessionId}/conversations/{conversationId}/settings` | any of `translateIncoming` and `readingLanguage` | the settings |
| `POST /api/ai/session/{sessionId}/conversations/{conversationId}/translations` | `language`, and `messageIds` with up to 20 message UUIDs | the translations and the failures |

```json
{ "translateIncoming": true, "readingLanguage": null }
```

`readingLanguage` is `null` for the language of the interface, which the browser knows and the server does not. That is why `language` is in the body of each request: a language tag, or the words of the person.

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
- A message that is not a received text is in neither list.

The answer can take minutes, because it waits for all messages. The tabs get each finished group earlier, over the WebSocket. One account has up to 3 translation requests at the provider at once, and the others wait. When the person leaves the chat, requests that are at the provider go on and are stored, because they are paid, and the others are not sent. After a failure that the other messages would meet too, such as a refused key, the requests that wait are not sent either. An answer that cannot be used, or a refusal that can be about the text, stops nothing, and no answer within a minute only when it happens for two people: one person must not be able to end the translation of a whole group.

A tab sends up to 2 of these requests at once, with up to 20 messages each and the newest first. New messages wait until one has ended and then go together. Only a click on **Try again** does not wait. Over HTTP/1.1, a browser has only six connections to a server, and with more of them in use, sending a message would have to wait.

Two tabs that ask for the same message at the same time cause one request.

## Realtime

Both events use the [envelope of the chat](realtime.md). Only the tabs of the same Zappaz account that show the session get them, and integrations never do.

| Event | `data` |
| --- | --- |
| `chat.translation.updated` | `conversationId`, `language` and `translations`, as in the answer above |
| `chat.translation.settings` | `conversationId` and `settings` |

There is no event for a deleted translation: `chat.message.upserted` brings the changed message.

## Code

The server part is in `internal/ai` (`translate.go`, `prompt.go`, `flights.go`). In the web app, `web/src/atoms/chat-translation.ts` decides what to ask for, and the components are `translation-menu.tsx` and `messages/message-translation.tsx` in `web/src/components/chat/`.
