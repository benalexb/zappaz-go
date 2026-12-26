import { expect, test } from 'bun:test'
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { z } from 'zod'
import { appResyncSchema, invalidationSchema } from '../../src/atoms/realtime-app.ts'
import {
  chatEventSchema,
  contactSchema,
  conversationSchema,
  historySyncProgressSchema,
  libraryPageSchema,
  mediaPageSchema,
  mediaSchema,
  messagePageSchema,
  messageSchema,
  subscribeAckSchema,
} from '../../src/lib/chat/schemas.ts'
import { logEventSchema, logSubscriptionAckSchema, webhookLogSchema } from '../../src/lib/realtime-schemas.ts'

// This file is web/test/contracts, one level under web/test, so the goldens are three levels up.
const directories = [
  fileURLToPath(new URL('../../../internal/chat/testdata/contracts', import.meta.url)),
  fileURLToPath(new URL('../../../internal/realtime/testdata/contracts', import.meta.url)),
]

const stateEvent = chatEventSchema(
  z.object({
    sessionId: z.uuid(),
    connected: z.boolean(),
    enabled: z.boolean(),
    syncStatus: z.enum(['idle', 'syncing', 'error']),
    syncProgress: historySyncProgressSchema.optional(),
  }),
)

const exact: Record<string, z.ZodType> = {
  'event-contact.json': chatEventSchema(z.object({ contact: contactSchema })),
  'event-typing.json': chatEventSchema(z.object({ conversationId: z.uuid() })),
  'event-conversation.json': chatEventSchema(z.object({ conversation: conversationSchema })),
  'event-conversation-deleted.json': chatEventSchema(
    z.object({ conversationId: z.uuid(), deletedAt: z.iso.datetime() }),
  ),
  'event-message.json': chatEventSchema(
    z.object({ message: messageSchema, source: z.enum(['live', 'history', 'send', 'update']) }),
  ),
  'event-media.json': chatEventSchema(z.object({ media: mediaSchema, message: messageSchema })),
  'event-state.json': stateEvent,
  'event-state-progress.json': stateEvent,
  'event-revoked.json': z.object({ sessionId: z.string() }),
  'resync.json': appResyncSchema,
  'log-entry.json': logEventSchema,
  'log-revoked.json': z.object({ sessionId: z.string(), webhookId: z.string() }),
  'webhook-log.json': webhookLogSchema,
}

function schemaFor(name: string): z.ZodType | undefined {
  const known = exact[name]
  if (known) return known
  if (name.startsWith('message-page-')) return messagePageSchema
  if (name.startsWith('media-page-')) return mediaPageSchema
  if (name.startsWith('library-page-')) return libraryPageSchema
  if (name.startsWith('message-')) return messageSchema
  if (name.startsWith('conversation-')) return conversationSchema
  if (name.startsWith('contact-')) return contactSchema
  if (name.startsWith('invalidate-')) return invalidationSchema
  if (name.startsWith('ack-subscribe-')) return subscribeAckSchema
  if (name.startsWith('ack-log-')) return logSubscriptionAckSchema
  return undefined
}

const files = directories.flatMap((directory) =>
  readdirSync(directory)
    .filter((name) => name.endsWith('.json'))
    .sort()
    .map((name) => ({ name, path: join(directory, name) })),
)

test('contract directories have goldens', () => {
  for (const directory of directories) {
    const count = readdirSync(directory).filter((name) => name.endsWith('.json')).length
    expect(count).toBeGreaterThan(0)
  }
})

for (const file of files) {
  test(file.name, () => {
    const schema = schemaFor(file.name)
    if (!schema) {
      console.error(file.name, 'no schema mapping')
      expect(schema).toBeTruthy()
      return
    }
    const result = schema.safeParse(JSON.parse(readFileSync(file.path, 'utf8')))
    if (!result.success) console.error(file.name, result.error.issues)
    expect(result.success).toBe(true)
    // The schemas also read some values that they do not know. Here each value has to come out as the server wrote it.
    expect(JSON.parse(readFileSync(file.path, 'utf8'))).toMatchObject(result.data as object)
  })
}
