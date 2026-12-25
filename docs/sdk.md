# TypeScript SDK

The [@zappaz/zappaz-lite-sdk](https://www.npmjs.com/package/@zappaz/zappaz-lite-sdk) package covers messages, media, groups, profile, privacy and webhooks of the Zappaz API. It is an ESM package with TypeScript declarations, no runtime dependencies and native `fetch`.

This guide uses the published version **0.3.0**. Do not use an older version with this server: 0.2.0 quotes by `message.id`, which is now the internal UUID. See the [SDK repository](https://github.com/viiniolliveira/zappaz-lite-sdk) and the declarations of the installed version for the full reference. The package tests use fixtures and local servers; check the integration with a real WhatsApp session before production.

## Requirements

- A reachable Zappaz API, over HTTPS in production.
- An existing session, enabled and connected for WhatsApp operations.
- An authorized API key, preferably restricted to the session.
- A runtime with Fetch, Web Crypto and AbortController. The SDK was exercised with Bun 1.4.3 and Node 25.2.1; other versions are not certified.

The SDK does not include the Zappaz server and does not create sessions. It does not cover administration, the local contact list, the WebSocket or MCP. Use it only on a server, never in a frontend.

## Installation

In the consuming project, not in this repository:

```sh
bun add @zappaz/zappaz-lite-sdk
```

Set the variables on the integration's server, without committing real values:

```dotenv
ZAPPAZ_BASE_URL=https://zappaz.example.com
ZAPPAZ_API_KEY=REPLACE_WITH_THE_KEY
ZAPPAZ_SESSION_ID=REPLACE_WITH_THE_SESSION
ZAPPAZ_WEBHOOK_SECRET=REPLACE_WITH_THE_SECRET
```

These variables belong to the consuming project; they are not new required settings of the Zappaz application. `baseUrl` is the API origin, without `/api/v1`; locally, use `http://localhost:3001`.

## Send messages

```ts
import { Zappaz } from '@zappaz/zappaz-lite-sdk'

function env(name: string): string {
  const value = process.env[name]
  if (!value) throw new Error(`Missing required variable: ${name}`)
  return value
}

const zappaz = new Zappaz({
  baseUrl: env('ZAPPAZ_BASE_URL'),
  apiKey: env('ZAPPAZ_API_KEY'),
  sessionId: env('ZAPPAZ_SESSION_ID'),
  timeoutMs: 10000,
})

await zappaz.messages.sendText({
  number: '5511999999999',
  message: 'Your order is confirmed!',
})

await zappaz.messages.sendDocument({
  number: '5511999999999',
  source: 'https://example.com/order.pdf',
  fileName: 'order.pdf',
})
```

Use one instance per session. Sending alone does not need `webhookSecret`. Media accepts a public URL, base64 or a data URL, not a local path; the API applies the limits and the outbound policy. An accepted send does not guarantee delivery to the recipient.

There are also methods for images, video, audio, contacts and locations, editing and deleting, binary and base64 downloads, and reading stored messages. Editing and downloading use the WhatsApp ID, not the chat's internal UUID.

## Receive messages by webhook

The receiver runs on the consumer's server. This complete example uses the runtime's `fetch`:

```sh
bun add @zappaz/zappaz-lite-sdk
```

Create `index.ts`:

```ts
import { Zappaz } from '@zappaz/zappaz-lite-sdk'

function env(name: string): string {
  const value = process.env[name]
  if (!value) throw new Error(`Missing required variable: ${name}`)
  return value
}

const zappaz = new Zappaz({
  baseUrl: env('ZAPPAZ_BASE_URL'),
  apiKey: env('ZAPPAZ_API_KEY'),
  sessionId: env('ZAPPAZ_SESSION_ID'),
  webhookSecret: env('ZAPPAZ_WEBHOOK_SECRET'),
  timeoutMs: 10000,
  onWebhookError: () => {
    // Use the integration's logger. Do not log payloads or sensitive causes.
    console.error('Failed to process a Zappaz webhook')
  },
})

zappaz.onMessage('text', async (ctx) => {
  if (ctx.message.text?.trim().toLowerCase() === 'hello') {
    await ctx.reply('Hello! How can I help?')
  }
})

export default {
  port: 3000,
  fetch(request: Request) {
    const url = new URL(request.url)
    if (request.method === 'POST' && url.pathname === '/webhooks/zappaz') {
      return zappaz.handleWebhook(request)
    }
    return new Response('Not found', { status: 404 })
  },
}
```

Run `bun run index.ts`. In Zappaz, register a public HTTPS URL that points to `/webhooks/zappaz`, with the same secret, the webhook enabled and the `inbound-message.upsert` event selected. Do not read the body before `handleWebhook`.

The 0.3.0 types declare `interactive.buttons[].text`, `interactive.list.buttonText` and `groupInvite.name` as `string`, but this server sends `null` when WhatsApp gives no value. Check them before you use them.

The receiver checks `X-Zappaz-Webhook-Secret`, size, JSON, envelope and session before it runs handlers. The secret is shared, not an HMAC; use HTTPS and make your handlers idempotent when it matters. The SDK does not offer deduplication, replay protection or exactly-once delivery.

`onMessage` ignores your own messages and outbound events. `ctx.reply(text)` sends to the same conversation, including groups, without quoting by default; `{ quote: true }` quotes with `message.messageId` (the WhatsApp ID). `message.id` is the internal UUID and `message.conversationId` identifies the stored conversation; both are null when there is no record. Fields such as `text`, `chatId`, `message.messageId` and quoted content can be missing or null. See the [webhook contract](webhook-payloads.md), and never quote on WhatsApp with the internal UUID.

## Text debounce and diagnostics

`onTextDebounced` collects messages until there is a pause. Use it **instead of** the immediate text handler when you want one answer per batch:

```ts
const cancel = zappaz.onTextDebounced({ delayMs: 10000 }, async (ctx) => {
  const text = ctx.messages.map((message) => message.text).filter(Boolean).join('\n')
  await ctx.reply(`I got your messages:\n${text}`)
})

// Call cancel() when the integration shuts down.
```

The buffer is in memory and loses messages on restart; it does not replace a durable queue. The webhook acknowledges receipt before the batch is processed; later failures go to `onWebhookError`, with no automatic retry.

Payload logs are off by default. `logWebhookPayloads` and `onWebhookPayload` can expose messages and personal data; turn them on only under a suitable data protection policy.

## Errors and limits

- The SDK sends the key in `x-api-key` and rejects redirects to protect it.
- There is no automatic retry. After a timeout a write may already have happened; do not repeat it blindly.
- Use `timeoutMs` and `signal` in the call options; respect `Retry-After` on 429 responses.
- HTTP errors use `ZappazError`; network failures and timeouts use `ZappazNetworkError`; invalid JSON responses use `ZappazProtocolError`.
- Do not log credentials, full webhook responses, media or raw causes. Webhook configuration responses contain secrets and extra headers.

## References

- [Package on npm](https://www.npmjs.com/package/@zappaz/zappaz-lite-sdk)
- [Code and full guide](https://github.com/viiniolliveira/zappaz-lite-sdk)
- [SDK methods](https://github.com/viiniolliveira/zappaz-lite-sdk/blob/main/docs/API.md)
- [SDK webhooks](https://github.com/viiniolliveira/zappaz-lite-sdk/blob/main/WEBHOOKS.md)
- [Integration API](api.md)
- [Webhook payloads](webhook-payloads.md)
