# AI providers

A person can connect their own account at an AI provider to Zappaz, in **AI providers** on the **Account** page. The [translation in the chat](chat/translation.md) and the [text of voice messages](chat/translation.md#voice-messages) use it.

## What works

| Provider | What to enter | Suggested model | For voice messages |
| --- | --- | --- | --- |
| OpenRouter | nothing, with [the button](#openrouter-with-one-button), or an API key | `anthropic/claude-haiku-5.5` | `openai/gpt-transcribe` |
| OpenAI | an API key of the API platform | `gpt-6-luna` | `gpt-transcribe` |
| Anthropic | an API key of the Claude Console that belongs to one workspace | `claude-haiku-5-5` | not possible: Anthropic has no such model |
| Other, compatible with OpenAI | the address of the API, such as `https://api.example.com/v1`, and an API key | none; every service has its own | none; enter one if the service has it |

The suggested models are small and cheap, and any other model of the provider can be entered. A subscription to ChatGPT or Claude is not an API account and does not work.

**Models on your own computer or network do not work.** The server sends its requests only to public addresses and only over HTTPS, so Ollama, LM Studio or a model at `localhost`, `192.168.…` or a name that leads to such an address is refused with `AI_ADDRESS_NOT_PERMITTED`. This protects the network of the server: otherwise every user could make it send requests to machines that only it can reach. No setting changes this. A model of your own needs a public HTTPS address in front of it, and a service that checks its key.

A compatible service has to answer `POST {address}/chat/completions` as OpenAI does, without streaming, and take the key as `Authorization: Bearer`. It gets the fields `model` and `messages`. For voice messages, it also has to answer `POST {address}/audio/transcriptions` with JSON that has `text`. It gets a form with `file` (an MP3 file), `model` and `response_format=json`. **Test** checks only the model for text.

## OpenRouter with one button

**Connect with OpenRouter** opens OpenRouter in the same tab. There the person signs in, allows Zappaz to have a key, and can give the key a limit. OpenRouter sends the browser back, and the connection is there, with the suggested models. **Edit** changes them.

- Every installation can use it. OpenRouter needs no registration of the app, and the way back is `APP_URL` with the path `/account/openrouter`. It has to be HTTPS, or `localhost` for development.
- The person has an hour to come back, and the code of OpenRouter is valid for 10 minutes. A return works once, only for the Zappaz account that started it, and only for its last start. Otherwise the page says `AI_SIGN_IN_EXPIRED`, and the person presses the button again. A restart of the server has the same effect. When the login ended in the meantime, the person signs in and the return goes on.
- When the person cancels at OpenRouter, nothing is connected.
- The server gets the key straight from OpenRouter, with the [PKCE flow](https://openrouter.ai/docs/guides/overview/auth/oauth). The browser never has it. From then on, it is like a key that was entered.
- Removing the connection deletes the key in Zappaz. It stays valid until the person deletes it at OpenRouter too, where its name is Zappaz unless they changed it.

There is no such button for ChatGPT or Claude: neither lets another app use a subscription for its API.

## Privacy and cost

- The provider gets the text and the recordings that it has to work on, under its own terms. An agent with an API key of the person, or an app that they connected, can ask for the text of voice messages too, over [MCP](mcp.md#reading-a-voice-message). [Chat translation](chat/translation.md#what-the-provider-gets) says what that is. For OpenAI, the server asks with `store: false` that the request is not kept in the project's logs.
- The provider charges the person whose key it is. Zappaz neither measures nor limits the spending; set a limit at the provider. The **Test** button is also a small paid request.
- A connection belongs to one Zappaz account. No other account can see or use it, and that includes the accounts of administrators. An administrator can set a new password for an account and sign in with it, though: the key stays hidden then, but it can be used. The connection is deleted with the account.

## The stored key

- The key is encrypted with AES-256-GCM, with a key derived from [`CLIENT_SECRET`](environment.md#client_secret). A copy of the database alone does not reveal it, but whoever has both can read it.
- After a change of `CLIENT_SECRET`, every key has to be entered again. The page marks these connections, and they answer `AI_KEY_UNREADABLE` until then. For a connection that came from the OpenRouter button, remove it and press the button again. When another connection is left, choose the new one for translation.
- The key never goes back to the browser. The page shows its last four characters, or nothing for a key with fewer than 12.
- The address of a connection cannot be changed, because the stored key would then go to another server. Add a new connection instead.

## Several connections

An account can have up to 20 connections, also several of the same provider, and up to 4 tests, sign-ins at OpenRouter and [drafts](chat/translation.md#messages-that-the-person-writes) running at once. The [translation of received messages](chat/translation.md#routes) has 3 requests of its own and waits for its turn. The text of voice messages has 2 more, which also wait, except those that an agent asks for over [MCP](mcp.md#reading-a-voice-message).

One connection is used for translation, and one for voice messages, which can be the same. For translation it is the first one that was added, and for voice messages the first one with a model for them, until the person chooses another. When the chosen one is removed, or loses its model for voice messages, no other takes its place, because the messages would then go to a provider that the person did not choose for it.

Connections to OpenRouter and OpenAI from before voice messages were possible got the suggested model for them, and one of them was chosen: the one for translation when it can do it. Nothing is sent to it before the person presses **Transcribe**, or an agent of theirs asks for a text with the MCP tool [`transcribe_voice_message`](mcp.md#reading-a-voice-message).

## Routes

For the web interface only: they need the login cookie, and an API key gets 403. That is why they are not under `/api/v1` and not in the OpenAPI document. The body limit is 16 KiB.

| Route | Body | Answer |
| --- | --- | --- |
| `GET /api/ai/connections` | | `data`: the connections, oldest first |
| `POST /api/ai/connections` | `provider`, `apiKey`, `model`, `baseUrl` only for `compatible`, and optionally `transcriptionModel`, but not for `anthropic` | 201 with the connection |
| `PATCH /api/ai/connections/{connectionId}` | any of `apiKey`, `model`, `translates: true`, `transcriptionModel` and `transcribes: true` | the connection |
| `DELETE /api/ai/connections/{connectionId}` | | `connectionId` |
| `POST /api/ai/connections/{connectionId}/test` | | `connectionId`, after the model has answered |
| `POST /api/ai/openrouter/start` | | `url`: the page of OpenRouter to open |
| `POST /api/ai/openrouter/finish` | `code` and `state` from the way back, `model`, and optionally `transcriptionModel` | 201 with the connection |

```json
{
  "id": "019b6d1c-0000-7000-8000-000000000001",
  "provider": "openrouter",
  "baseUrl": null,
  "keyHint": "9f3a",
  "model": "anthropic/claude-haiku-5.5",
  "translates": true,
  "transcriptionModel": "openai/gpt-transcribe",
  "transcribes": true,
  "needsKey": false
}
```

`transcriptionModel` is `null` for a connection without a model for voice messages. It cannot be chosen for them, and setting `null` for the chosen one ends the choice.

## Errors

| Code | Status | Meaning |
| --- | --- | --- |
| `AI_CONNECTION_NOT_FOUND` | 404 | No such connection, or it belongs to somebody else |
| `AI_CONNECTION_LIMIT_REACHED` | 409 | The account has 20 connections |
| `AI_KEY_UNREADABLE` | 409 | The key has to be entered again, because `CLIENT_SECRET` has changed |
| `AI_KEY_REFUSED` | 400 | The provider does not accept the key |
| `AI_NO_CREDIT` | 400 | No credit left at the provider, or its spending limit is reached |
| `AI_MODEL_NOT_FOUND` | 400 | The provider does not know the model. Also when the address of a compatible service is wrong |
| `AI_REQUEST_REFUSED` | 400 | The provider refused the request, for example a model that the key may not use, or blocked content |
| `AI_RATE_LIMITED` | 429 | The provider limits the number of requests |
| `AI_BUSY` | 429 | Four tests, sign-ins, drafts or suggestions of a language of this account are already running. Also when this account already has 20 voice messages that are transcribed or wait, or over MCP 2 that are transcribed. The translation of received messages always waits instead |
| `AI_UNAVAILABLE` | 502 | No answer within a minute, or one that cannot be used |
| `AI_ADDRESS_NOT_PERMITTED` | 400 | The address is not public |
| `AI_SIGN_IN_EXPIRED` | 409 | The return from OpenRouter came too late or a second time, or has no matching start |
| `AI_NOT_CONNECTED` | 409 | No connection is chosen for translation. Only in [chat translation](chat/translation.md#routes) |
| `AI_TEXT_TOO_LONG` | | The message has more than 12,000 characters. Only for a received message in chat translation |
| `AI_NO_TRANSCRIPTION` | 409 | No connection is chosen for [voice messages](chat/translation.md#voice-messages), or the one to choose has no model for them |
| `AI_AUDIO_TOO_LONG` | 400 | The recording has more than 15 minutes |

A `RATE_LIMITED` means that all 16 requests to providers that the server allows at once were taken for 20 seconds. For a voice message, it can also mean that the server was busy with converting other recordings, of which it does 2 at once.

The server logs the status and the kind of an error, and never the text of the provider, which can repeat a part of the key or of the message.
