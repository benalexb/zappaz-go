// The zappaz-lite side of the benchmark: its real server, whose sessions get messages from a corpus instead of
// WhatsApp. tools/bench/replay/main.go is its twin, so change both together. run.ts mounts this file in the
// zappaz-lite image and starts it from /app. It imports zappaz-lite by path and changes no file of it.
import { createReadStream } from 'node:fs'
import { createInterface } from 'node:readline'
import { parseArgs } from 'node:util'

const { values } = parseArgs({
  options: {
    corpus: { type: 'string', default: '' },
    sessions: { type: 'string', default: '1' },
    rate: { type: 'string', default: '0' },
    warmup: { type: 'string', default: '0' },
    messages: { type: 'string', default: '100' },
  },
})
const sessionCount = Number(values.sessions)
const rate = Number(values.rate)
const warmup = Number(values.warmup)
const messageCount = Number(values.messages)

type Record_ = {
  info: Uint8Array
  remoteJidAlt?: string
  participantAlt?: string
  addressingMode: string
}
type Handler = (events: Record<string, unknown>) => Promise<void>

const records: Record_[] = []
for await (const line of createInterface({ input: createReadStream(values.corpus) })) {
  if (records.length === warmup + messageCount) break
  const record = JSON.parse(line)
  records.push({ ...record, info: new Uint8Array(Buffer.from(record.info, 'base64')) })
}
if (records.length < warmup + messageCount)
  throw new Error(`the corpus has ${records.length} messages, and the run needs ${warmup + messageCount}`)

const app = process.cwd()
const { proto } = await import(`${app}/node_modules/baileys/lib/index.js`)
const { WhatsappSession } = await import(`${app}/server/src/lib/whatsapp-session.ts`)

// No session can reach WhatsApp: each one gets a client that only takes the listener of the app.
const handlers = new Map<string, Handler>()
WhatsappSession.prototype.createClient = async function (this: any) {
  const session = this
  this.client = {
    // The app sets the JID after this call, and copies it from here when the connection opens.
    user: {
      get id() {
        return session.jid
      },
    },
    ev: {
      process: (handler: Handler) => {
        handlers.set(this.id, handler)
      },
    },
    signalRepository: { lidMapping: { getPNForLID: async () => null } },
    profilePictureUrl: async () => undefined,
  }
  this.attachEventListeners(this.client)
}

await import(`${app}/server/src/app.ts`)
const port = process.env.PORT ?? '3001'
while (!(await fetch(`http://127.0.0.1:${port}/health`).then((r) => r.ok, () => false))) await Bun.sleep(5)

const sessions = Array.from({ length: sessionCount }, (_, i) => {
  const handler = handlers.get(`bench-${String(i).padStart(4, '0')}`)
  if (!handler) throw new Error(`session ${i} was not loaded`)
  return handler
})
for (const handler of sessions) await handler({ 'connection.update': { connection: 'open' } })

const input = createInterface({ input: process.stdin })[Symbol.asyncIterator]()
// The prefix tells these lines from the log.
async function say(message: unknown) {
  process.stdout.write(`BENCH ${JSON.stringify(message)}\n`)
  await input.next()
}

// Baileys gives a WebMessageInfo whose key also has the other forms of the JIDs.
function event(record: Record_) {
  const info = proto.WebMessageInfo.decode(record.info)
  if (record.remoteJidAlt) info.key.remoteJidAlt = record.remoteJidAlt
  if (record.participantAlt) info.key.participantAlt = record.participantAlt
  info.key.addressingMode = record.addressingMode
  return { 'messages.upsert': { type: 'notify', messages: [info] } }
}

// The nearest rank, as in replay/main.go.
function summarize(ms: Float64Array) {
  if (!ms.length) return { p50: 0, p99: 0, max: 0 }
  ms.sort()
  const at = (percent: number) => ms[Math.max(Math.ceil((percent * ms.length) / 100), 1) - 1]
  return { p50: at(50), p99: at(99), max: at(100) }
}

// Each session gets one message at a time. With a rate, a message is due at a fixed time, also when the one before it
// was slow. The sessions are spread over the first interval.
async function replay(part: Record_[], perSecond: number) {
  const total = sessions.length * part.length
  const handlerMs = new Float64Array(total)
  const scheduleMs = new Float64Array(total)
  const step = perSecond > 0 ? 1000 / perSecond : 0
  const start = performance.now()
  await Promise.all(
    sessions.map(async (handler, i) => {
      const first = start + (step * i) / sessions.length
      for (const [j, record] of part.entries()) {
        const wait = first + step * j - performance.now()
        // Bun.sleep cuts the fraction off, and then the message would start before it is due.
        if (step && wait > 0) await Bun.sleep(Math.ceil(wait))
        const began = performance.now()
        await handler(event(record))
        const end = performance.now()
        handlerMs[i * part.length + j] = end - began
        scheduleMs[i * part.length + j] = end - (step ? first + step * j : began)
      }
    }),
  )
  const seconds = (performance.now() - start) / 1000
  return {
    event: 'result',
    messages: total,
    seconds,
    handlerMs: summarize(handlerMs),
    scheduleMs: summarize(scheduleMs),
  }
}

await say({ event: 'loaded' })
await replay(records.slice(0, warmup), 0)
await say({ event: 'warm' })
await say(await replay(records.slice(warmup), rate))
process.exit(0)
