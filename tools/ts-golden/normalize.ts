// Reads §13.13 *.input.json files and writes the TypeScript normalizer output.
// Run from the zappaz-lite checkout so its dependencies resolve. See Makefile golden-ts.
import { readdir, readFile, writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import { proto } from '../../../zappaz-lite/node_modules/baileys/lib/index.js'
import { webhookMessage } from '../../../zappaz-lite/server/src/lib/webhook-message.ts'
import { normalizeWhatsappMessage } from '../../../zappaz-lite/server/src/lib/whatsapp-event-normalizer.ts'

const dir = process.argv[2]
if (!dir) throw new Error('usage: normalize.ts <testdata dir>')

const names = (await readdir(dir)).filter((name) => name.endsWith('.input.json')).sort()
for (const name of names) {
  const input = JSON.parse(await readFile(join(dir, name), 'utf8')) as {
    sessionId?: string
    ownJid?: string | null
    remoteJidAlt?: string
    participantAlt?: string
    addressingMode?: string
    info?: Record<string, unknown>
    webhook?: { id?: string; conversationId?: string; messageId?: string } | null
  }
  const info = proto.WebMessageInfo.fromObject(input.info ?? {})
  info.key ??= proto.MessageKey.create()
  if (input.remoteJidAlt) info.key.remoteJidAlt = input.remoteJidAlt
  if (input.participantAlt) info.key.participantAlt = input.participantAlt
  if (input.addressingMode) info.key.addressingMode = input.addressingMode
  const outPath = join(dir, name.replace(/\.input\.json$/, '.ts.json'))
  try {
    const normalized = normalizeWhatsappMessage(input.sessionId ?? 's', info, input.ownJid)
    const body: { normalized: unknown; webhook?: unknown } = { normalized }
    if ('webhook' in input) {
      body.webhook = webhookMessage(
        normalized,
        input.webhook
          ? {
              id: input.webhook.id ?? '',
              conversationId: input.webhook.conversationId ?? '',
              messageId: input.webhook.messageId ?? '',
            }
          : null,
      )
    }
    await writeFile(outPath, `${JSON.stringify(body, null, 2)}\n`)
  } catch (err) {
    const code =
      err && typeof err === 'object' && 'code' in err && typeof err.code === 'string'
        ? err.code
        : null
    if (!code) throw err
    await writeFile(outPath, `${JSON.stringify({ normalized: null, error: { code } }, null, 2)}\n`)
  }
}
