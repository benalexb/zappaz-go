// Compares zappaz-go with zappaz-lite without WhatsApp. See docs/benchmarks/README.md.
// Both apps run in their production images, one at a time, on a Docker network without internet.
import { randomBytes } from 'node:crypto'
import { mkdir, mkdtemp, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { parseArgs } from 'node:util'
import {
  alternate,
  cpuScript,
  type Memory,
  numbers,
  overloaded,
  parseCpuSeconds,
  parseMemory,
  procScript,
  slope,
  spread,
  table,
  whole,
} from './lib.ts'

const root = resolve(import.meta.dir, '../..')
const usage = `usage: bun tools/bench/run.ts footprint|replay [options]

  --apps go,lite       apps to run
  --repeat 5           rounds (replay) or measured starts (footprint, 20)
  --app-cpus 0-3       CPUs of the app (Docker --cpuset-cpus)
  --db-cpus 4-5        CPUs of PostgreSQL
  --app-memory 512m    memory limit of the app
  --out FILE           also write the results as JSON
footprint:
  --idle 600           seconds that each app idles before the last measurement
replay:
  --sessions 1,10,50,100  simulated sessions
  --rate 1             messages per second for each session; 0 is as fast as possible
  --messages 120       measured messages for each session
  --warmup 20          messages for each session before the measurement`

type App = 'go' | 'lite'
type Percentiles = { p50: number; p99: number; max: number }
type ReplayResult = { messages: number; seconds: number; handlerMs: Percentiles; scheduleMs: Percentiles }

const { positionals, values: opt } = parseArgs({
  allowPositionals: true,
  options: {
    apps: { type: 'string', default: 'go,lite' },
    repeat: { type: 'string' },
    'app-cpus': { type: 'string' },
    'db-cpus': { type: 'string' },
    'app-memory': { type: 'string' },
    out: { type: 'string' },
    idle: { type: 'string', default: '600' },
    sessions: { type: 'string', default: '1,10,50,100' },
    rate: { type: 'string', default: '1' },
    messages: { type: 'string', default: '120' },
    warmup: { type: 'string', default: '20' },
  },
})
const command = positionals[0]
if (positionals.length !== 1 || (command !== 'footprint' && command !== 'replay')) {
  console.error(usage)
  process.exit(2)
}
const apps = opt.apps.split(',') as App[]
if (apps.some((app) => app !== 'go' && app !== 'lite')) throw new Error('--apps must be go, lite or go,lite')
const [idle] = numbers(opt.idle, 'idle', 0)
const [repeat] = whole(opt.repeat ?? (command === 'footprint' ? '20' : '5'), 'repeat', 1)

const image = { go: 'zappaz-go:bench', lite: 'zappaz-lite:bench' }
const run = `zappaz-bench-${process.pid}`
const db = `${run}-pg`
const postgres = 'postgres:17-alpine'
const secret = randomBytes(32).toString('hex')
const files = await mkdtemp(join(tmpdir(), 'zappaz-bench-'))

// After a signal, nothing new may start: cleanup is removing the containers.
let stopping = false

async function sh(cmd: string[], input?: string, always = false): Promise<string> {
  if (stopping && !always) throw new Error('stopped')
  const child = Bun.spawn(cmd, { stdin: input === undefined ? 'ignore' : new Blob([input]), stdout: 'pipe', stderr: 'pipe' })
  const [out, err, code] = await Promise.all([new Response(child.stdout).text(), new Response(child.stderr).text(), child.exited])
  if (code !== 0) throw new Error(`${cmd.slice(0, 4).join(' ')} … exited with ${code}: ${err.trim() || out.trim()}`)
  return out.trim()
}
const docker = (...args: string[]) => sh(['docker', ...args])
const dockerAlways = (...args: string[]) => sh(['docker', ...args], undefined, true)
const sql = (database: string, query: string) =>
  sh(['docker', 'exec', '-i', db, 'psql', '-U', 'postgres', '-d', database, '-v', 'ON_ERROR_STOP=1', '-qAt'], query)

function limits(): string[] {
  return [
    // Only the image of zappaz-go has a health check. It starts a process every 15 s, which is not work of the server.
    '--no-healthcheck',
    ...(opt['app-cpus'] ? ['--cpuset-cpus', opt['app-cpus']] : []),
    ...(opt['app-memory'] ? ['--memory', opt['app-memory'], '--memory-swap', opt['app-memory']] : []),
  ]
}

function env(app: App, database: string): string[] {
  const vars = {
    [app === 'go' ? 'APP_ENV' : 'NODE_ENV']: 'production',
    DATABASE_URL: `postgresql://postgres:postgres@${db}:5432/${database}`,
    CLIENT_SECRET: secret,
    APP_URL: 'https://bench.test',
    PORT: '3001',
    // The corpus has a fixed date, so the hourly job must not delete its messages.
    MESSAGE_RETENTION_DAYS: 'off',
  }
  return Object.entries(vars).flatMap(([name, value]) => ['-e', `${name}=${value}`])
}

const memory = async (container: string) => parseMemory(await docker('exec', container, 'sh', '-c', procScript))
// The commands of this tool in the container count too, so read this last before a measurement and first after it.
const cpuSeconds = async (container: string) => parseCpuSeconds(await docker('exec', container, 'sh', '-c', cpuScript))

async function setup() {
  await docker('network', 'create', '--internal', run)
  await docker(
    ...['run', '-d', '--rm', '--name', db, '--network', run, '-e', 'POSTGRES_PASSWORD=postgres', '--shm-size', '256m'],
    ...(opt['db-cpus'] ? ['--cpuset-cpus', opt['db-cpus']] : []),
    ...[postgres, '-c', 'shared_preload_libraries=pg_stat_statements', '-c', 'max_connections=200'],
  )
  // During initdb the server only has a socket, so ask over TCP.
  for (let i = 0; ; i++) {
    try {
      await docker('exec', db, 'pg_isready', '-h', '127.0.0.1', '-U', 'postgres')
      break
    } catch (error) {
      if (i === 120) throw error
      await Bun.sleep(500)
    }
  }
  await sql('postgres', 'CREATE EXTENSION pg_stat_statements')
  for (const app of apps) {
    await sql('postgres', `CREATE DATABASE template_${app}`)
    const migrate = app === 'go' ? ['migrate'] : ['bun', 'run', 'db:migrate:deploy']
    const once = ['run', '--rm', '--name', `${run}-setup`, '--network', run, ...env(app, `template_${app}`)]
    await docker(...once, image[app], ...migrate)
    // Neither app starts without an administrator. Made here, no measured start has to hash a password.
    const admin = ['-e', 'ADMIN_EMAIL=bench@bench.test', '-e', `ADMIN_PASSWORD=${secret}`]
    await docker(...once, ...admin, image[app], ...(app === 'go' ? ['create-admin'] : ['bun', 'run', 'db:create-admin']))
  }
}

// cleanup removes what this process made: the names have the process id. A container that was just starting can appear
// after the list, and then the network is still in use, so it tries again.
async function cleanup() {
  stopping = true
  await rm(files, { recursive: true, force: true })
  for (let attempt = 1; ; attempt++) {
    try {
      const ours = (await dockerAlways('ps', '-aq', '--filter', `name=^${run}-`)).split('\n').filter(Boolean)
      if (ours.length) await dockerAlways('rm', '-f', '-v', ...ours)
      const network = await dockerAlways('network', 'ls', '-q', '--filter', `name=^${run}$`)
      if (network) await dockerAlways('network', 'rm', run)
      return
    } catch (error) {
      if (attempt === 20) throw error
      await Bun.sleep(500)
    }
  }
}

async function environment() {
  const info = JSON.parse(await docker('info', '--format', '{{json .}}'))
  const commit = (name: string) => docker('image', 'inspect', '--format', '{{index .Config.Labels "zappaz.bench.commit"}}', name)
  const cpu = /model name\s*:\s*(.+)/.exec(await docker('run', '--rm', postgres, 'cat', '/proc/cpuinfo'))?.[1]
  return {
    date: new Date().toISOString(),
    cpu: cpu ?? info.Architecture,
    cpus: info.NCPU,
    memoryBytes: info.MemTotal,
    system: `${info.OperatingSystem}, ${info.KernelVersion}`,
    docker: info.ServerVersion,
    postgres: await docker('run', '--rm', postgres, 'postgres', '--version'),
    commits: Object.fromEntries(await Promise.all(apps.map(async (app) => [app, await commit(image[app])]))),
    options: { ...opt, repeat },
  }
}

// ---- footprint

// startApp starts a container and returns the seconds until /health answers. Both times come from the machine that runs
// Docker, which on a Mac is a virtual machine that this process cannot reach. So the container of PostgreSQL asks, and
// it starts to ask before the app starts. The app shares its network, because the name of a container that does not run
// yet takes half a second to look up.
async function startApp(name: string, args: string[]): Promise<number> {
  const ask = `i=0; until wget -q -T 1 -O /dev/null http://127.0.0.1:3001/health 2>/dev/null; do
    i=$((i + 1)); [ $i -gt 30000 ] && exit 1; usleep 2000; done
    psql -U postgres -qAtc 'SELECT extract(epoch FROM clock_timestamp())'`
  const answered = docker('exec', db, 'sh', '-c', ask)
  answered.catch(() => {}) // reported below, unless the start fails first
  await docker('run', '-d', '--name', name, '--network', `container:${db}`, ...args)
  const exited = docker('wait', name).then(async () => {
    throw new Error(`the app stopped: ${await docker('logs', '--tail', '20', name)}`)
  })
  exited.catch(() => {})
  const at = Number(await Promise.race([answered, exited]))
  return at - Date.parse(await docker('inspect', '--format', '{{.State.StartedAt}}', name)) / 1000
}

// imageBytes is the size of the image after gzip.
async function imageBytes(name: string): Promise<number> {
  const save = Bun.spawn(['docker', 'save', name], { stdout: 'pipe', stderr: 'inherit' })
  const gzip = Bun.spawn(['gzip', '-c'], { stdin: save.stdout, stdout: 'pipe', stderr: 'inherit' })
  let bytes = 0
  for await (const chunk of gzip.stdout) bytes += chunk.length
  if ((await save.exited) !== 0 || (await gzip.exited) !== 0) throw new Error(`could not save the image ${name}`)
  return bytes
}

async function footprint(save: (part: object) => Promise<void>) {
  type Variant = { app: App; name: string; cmd: string[] }
  const variants = apps.flatMap((app): Variant[] =>
    app === 'go'
      ? [{ app, name: 'zappaz-go', cmd: [] }]
      : [
          { app, name: 'zappaz-lite', cmd: [] },
          // zappaz-go migrates inside its server. The image of zappaz-lite does it in a process before the server.
          { app, name: 'zappaz-lite, no migration step', cmd: ['bun', 'run', 'start'] },
        ],
  )
  const start = async (v: Variant) => {
    const name = `${run}-app`
    const seconds = await startApp(name, [...limits(), ...env(v.app, `template_${v.app}`), image[v.app], ...v.cmd])
    return { name, seconds, at: await memory(name) }
  }
  const stop = (name: string) => docker('rm', '-f', '-v', name)
  const results = variants.map((v) => ({
    name: v.name,
    starts: [] as { seconds: number; pssKib: number; rssKib: number }[],
    idle: null as null | (Memory & { idleCpuSeconds: number }),
  }))
  for (let round = -1; round < repeat; round++) {
    for (const i of alternate([...variants.keys()], round + 1)) {
      const { name, seconds, at } = await start(variants[i])
      // The first start of each variant is a warm-up: it reads the image from the disk.
      if (round >= 0) results[i].starts.push({ seconds, pssKib: at.pssKib, rssKib: at.rssKib })
      await stop(name)
    }
    console.error(round < 0 ? 'warm-up done' : `start ${round + 1} of ${repeat} done`)
  }
  for (const [i, v] of variants.entries()) {
    if (v.cmd.length) continue
    const { name } = await start(v)
    const before = await cpuSeconds(name)
    await Bun.sleep(idle * 1000)
    const idleCpuSeconds = (await cpuSeconds(name)) - before
    results[i].idle = { ...(await memory(name)), idleCpuSeconds }
    await stop(name)
  }
  const sizes: Record<string, number> = {}
  for (const app of apps) sizes[app] = await imageBytes(image[app])

  const mib = (kib: number) => kib / 1024
  console.log(
    table(
      ['', ...results.map((r) => r.name)],
      [
        ['Compressed image, MB', ...variants.map((v) => (sizes[v.app] / 1e6).toFixed(1))],
        ['Start to /health, s', ...results.map((r) => spread(r.starts.map((s) => s.seconds), 3))],
        ['Memory at /health, MiB (PSS)', ...results.map((r) => spread(r.starts.map((s) => mib(s.pssKib)), 1))],
        [`Memory after ${idle} s idle, MiB (PSS)`, ...results.map((r) => (r.idle ? mib(r.idle.pssKib).toFixed(1) : ''))],
        ['Peak memory, MiB (RSS)', ...results.map((r) => (r.idle ? mib(r.idle.peakKib).toFixed(1) : ''))],
        [`CPU in ${idle} s idle, s`, ...results.map((r) => (r.idle ? r.idle.idleCpuSeconds.toFixed(2) : ''))],
      ],
    ),
  )
  await save({ imageBytes: sizes, results })
}

// ---- replay

const insertSessions = {
  go: (n: number) => `
    INSERT INTO wa_sessions (id, status, jid, display_name)
      SELECT 'bench-' || lpad(i::text, 4, '0'), 'close', (551100000000 + i) || '@s.whatsapp.net', 'Bench' FROM generate_series(0, ${n - 1}) i;
    INSERT INTO wa_configs (session_id) SELECT id FROM wa_sessions;`,
  lite: (n: number) => `
    INSERT INTO "WaSession" (id, status, jid, "displayName", "updatedAt")
      SELECT 'bench-' || lpad(i::text, 4, '0'), 'close', (551100000000 + i) || '@s.whatsapp.net', 'Bench', now() FROM generate_series(0, ${n - 1}) i;
    INSERT INTO "WaConfig" (id, "sessionId", "updatedAt") SELECT id, id, now() FROM "WaSession";`,
}

// Both apps got the same messages, so what they stored must be the same too.
const storedMessages = {
  go: `SELECT concat_ws('|', m.session_id, m.message_id, c.jid, m.from_me, m.sender_jid, m.sender_name, m.type, m.text,
      m.has_link, extract(epoch FROM m.sent_at)::bigint, f.kind, f.mime_type, f.file_name, f.size) AS line
    FROM wa_messages m JOIN wa_conversations c ON c.id = m.conversation_id LEFT JOIN wa_message_media f ON f.message_id = m.id`,
  lite: `SELECT concat_ws('|', m."sessionId", m."messageId", c.jid, m."fromMe", m."senderJid", m."senderName", m.type, m.text,
      m."hasLink", extract(epoch FROM m."sentAt")::bigint, f.kind, f."mimeType", f."fileName", f.size) AS line
    FROM "WaMessage" m JOIN "WaConversation" c ON c.id = m."conversationId" LEFT JOIN "WaMessageMedia" f ON f."messageId" = m.id`,
}

type Counters = { statements: number; walBytes: number; databaseBytes: number }

async function counters(database: string): Promise<Counters> {
  const row = await sql(
    database,
    `SELECT coalesce(sum(calls), 0), pg_wal_lsn_diff(pg_current_wal_lsn(), '0/0'), pg_database_size(current_database())
     FROM public.pg_stat_statements s JOIN pg_database d ON d.oid = s.dbid WHERE d.datname = current_database()`,
  )
  const [statements, walBytes, databaseBytes] = row.split('|').map(Number)
  return { statements, walBytes, databaseBytes }
}

async function replayOnce(app: App, sessions: number, rate: number, warmup: number, messages: number) {
  const database = 'bench'
  await sql('postgres', `DROP DATABASE IF EXISTS ${database} WITH (FORCE)`)
  await sql('postgres', `CREATE DATABASE ${database} TEMPLATE template_${app}`)
  await sql(database, `CREATE EXTENSION IF NOT EXISTS pg_stat_statements; ${insertSessions[app](sessions)} ANALYZE; CHECKPOINT;`)
  const name = `${run}-app`
  const args = ['--corpus', '/bench/corpus.jsonl', '--sessions', sessions, '--rate', rate, '--warmup', warmup, '--messages', messages]
  if (stopping) throw new Error('stopped')
  const child = Bun.spawn(
    [
      ...['docker', 'run', '-i', '--rm', '--name', name, '--network', run, ...limits(), ...env(app, database)],
      ...['-v', `${files}/corpus.jsonl:/bench/corpus.jsonl:ro`],
      ...(app === 'go'
        ? ['-v', `${root}/bin/bench/replay:/bench/replay:ro`, '--entrypoint', '/bench/replay', image.go]
        : ['-v', `${root}/tools/bench/replay-lite.ts:/bench/replay-lite.ts:ro`, image.lite]),
      ...(app === 'lite' ? ['bun', '--no-env-file', '--tsconfig-override', './server/tsconfig.json', '/bench/replay-lite.ts'] : []),
      ...args.map(String),
    ],
    { stdin: 'pipe', stdout: 'pipe', stderr: Bun.file(join(files, 'stderr.log')) },
  )
  const log: string[] = []
  const lines = (async function* () {
    let rest = ''
    const decoder = new TextDecoder()
    for await (const chunk of child.stdout) {
      const parts = (rest + decoder.decode(chunk, { stream: true })).split('\n')
      rest = parts.pop() ?? ''
      yield* parts
    }
  })()
  const expectEvent = async (event: string) => {
    for (;;) {
      const { value, done } = await lines.next()
      if (done) {
        const err = await Bun.file(join(files, 'stderr.log')).text()
        throw new Error(`${app} stopped before "${event}":\n${[...log.slice(-20), err.slice(-3000)].join('\n')}`)
      }
      if (!value.startsWith('BENCH ')) {
        log.push(value)
        continue
      }
      const message = JSON.parse(value.slice('BENCH '.length))
      if (message.event !== event) throw new Error(`${app} sent "${message.event}" and not "${event}"`)
      return message
    }
  }
  const go = () => {
    child.stdin.write('\n')
    child.stdin.flush()
  }

  await expectEvent('loaded')
  const loaded = await memory(name)
  go()
  await expectEvent('warm')
  await sql(database, 'SELECT pg_stat_statements_reset(); CHECKPOINT;')
  const before = await counters(database)
  const [dbBefore, appBefore] = [await cpuSeconds(db), await cpuSeconds(name)]
  go()
  const result: ReplayResult = await expectEvent('result')
  const [appCpu, dbCpu] = [(await cpuSeconds(name)) - appBefore, (await cpuSeconds(db)) - dbBefore]
  const [memoryAfter, after] = [await memory(name), await counters(database)]
  go()
  child.stdin.end()
  // The rest of the log, which the container must be able to write.
  for await (const line of lines) log.push(line)
  if ((await child.exited) !== 0) throw new Error(`${app} exited with ${child.exitCode}:\n${log.slice(-20).join('\n')}`)

  const [stored, digest] = (
    await sql(database, `SELECT count(*), md5(string_agg(md5(line), '' ORDER BY line COLLATE "C")) FROM (${storedMessages[app]}) x`)
  ).split('|')
  if (Number(stored) !== sessions * (warmup + messages))
    throw new Error(`${app} stored ${stored} of ${sessions * (warmup + messages)} messages:\n${log.slice(-20).join('\n')}`)
  return {
    app,
    sessions,
    rate,
    digest,
    ...result,
    loaded,
    after: memoryAfter,
    cpuSeconds: appCpu,
    databaseCpuSeconds: dbCpu,
    statements: after.statements - before.statements,
    walBytes: after.walBytes - before.walBytes,
    databaseBytes: after.databaseBytes - before.databaseBytes,
  }
}

async function replay(save: (part: object) => Promise<void>) {
  const [messages] = whole(opt.messages, 'messages', 1)
  const [warmup] = whole(opt.warmup, 'warmup', 0)
  const sessionCounts = whole(opt.sessions, 'sessions', 1)
  const rates = numbers(opt.rate, 'rate', 0)
  // In a container, because the program is built for Linux.
  const replayProgram = ['-v', `${root}/bin/bench/replay:/bench/replay:ro`, '--entrypoint', '/bench/replay', image.go]
  const corpus = await docker('run', '--rm', '--name', `${run}-corpus`, ...replayProgram, 'corpus', '-messages', String(warmup + messages))
  await Bun.write(join(files, 'corpus.jsonl'), corpus)
  await sh(['chmod', '-R', 'a+rX', files])
  const runs: Awaited<ReturnType<typeof replayOnce>>[] = []
  for (let round = 0; round < repeat; round++)
    for (const sessions of sessionCounts)
      for (const rate of rates) {
        for (const app of alternate(apps, round)) {
          runs.push(await replayOnce(app, sessions, rate, warmup, messages))
          await save({ runs })
          console.error(`round ${round + 1} of ${repeat}: ${app}, ${sessions} session(s), rate ${rate} done`)
        }
        const digests = new Set(runs.filter((r) => r.sessions === sessions).map((r) => r.digest))
        if (digests.size > 1) throw new Error(`the apps stored different messages (${sessions} sessions)`)
      }

  const rows = sessionCounts.flatMap((sessions) =>
    rates.flatMap((rate) =>
      apps.map((app) => {
        const set = runs.filter((r) => r.app === app && r.sessions === sessions && r.rate === rate)
        const show = (digits: number, pick: (r: (typeof runs)[number]) => number) => spread(set.map(pick), digits)
        return [
          ...[`zappaz-${app}`, String(sessions) + (set.some(overloaded) ? ' (overloaded)' : ''), rate ? String(rate) : 'max'],
          show(0, (r) => r.messages / r.seconds),
          ...[show(1, (r) => r.handlerMs.p50), show(1, (r) => r.scheduleMs.p50), show(1, (r) => r.scheduleMs.p99)],
          ...[show(1, (r) => r.loaded.pssKib / 1024), show(1, (r) => r.after.pssKib / 1024), show(1, (r) => r.after.peakKib / 1024)],
          ...[show(2, (r) => (r.cpuSeconds * 1000) / r.messages), show(2, (r) => (r.databaseCpuSeconds * 1000) / r.messages)],
          ...[show(1, (r) => r.statements / r.messages), show(1, (r) => r.walBytes / r.messages / 1024)],
        ]
      }),
    ),
  )
  const header = [
    ...['App', 'Sessions', 'Rate for each', 'Messages/s', 'Handler p50 ms', 'Delay p50 ms', 'Delay p99 ms', 'MiB before', 'MiB after', 'MiB peak'],
    ...['App CPU ms/message', 'Database CPU ms/message', 'SQL/message', 'WAL KiB/message'],
  ]
  console.log(table(header, rows))
  // At the highest speed, the memory depends on the load and not on the number of sessions.
  for (const app of apps)
    for (const rate of rates.filter((r) => r > 0)) {
      const set = runs.filter((r) => r.app === app && r.rate === rate && !overloaded(r))
      const before = slope(set.map((r) => ({ x: r.sessions, y: r.loaded.pssKib })))
      const after = slope(set.map((r) => ({ x: r.sessions, y: r.after.pssKib })))
      if (before === null || after === null) continue
      console.log(`\nzappaz-${app}, rate ${rate}: each added session takes ${before.toFixed(0)} KiB before and ${after.toFixed(0)} KiB after the messages`)
    }
}

async function main() {
  const about = await environment()
  await setup()
  const out = opt.out
  if (out) await mkdir(dirname(resolve(out)), { recursive: true })
  // replay saves after every run, so that a failure after hours does not lose the runs before it.
  const save = async (part: object) => {
    if (out) await Bun.write(out, `${JSON.stringify({ command, environment: about, ...part }, null, 2)}\n`)
  }
  await (command === 'footprint' ? footprint(save) : replay(save))
}

const stopped = new Promise<never>((_, reject) => {
  for (const signal of ['SIGINT', 'SIGTERM'] as const)
    process.on(signal, () => {
      stopping = true
      reject(new Error('stopped'))
    })
})
let failed = false
const work = main()
work.catch(() => {}) // after a signal, it fails later than the race
try {
  await Promise.race([work, stopped])
} catch (error) {
  failed = true
  console.error(error instanceof Error ? error.message : error)
}
await cleanup()
process.exit(failed ? 1 : 0)
