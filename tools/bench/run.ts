// Compares zappaz-go with zappaz-lite without WhatsApp. See docs/benchmarks/README.md.
// Both apps run in their production images, one at a time, on a Docker network without internet.
import { randomBytes } from 'node:crypto'
import { mkdir, mkdtemp, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { parseArgs } from 'node:util'
import { alternate, numbers, type Processes, parseProcesses, procScript, slope, spread, table, whole } from './lib.ts'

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
  --sessions 1,10,100  simulated sessions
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
const [repeat] = whole(opt.repeat ?? (command === 'footprint' ? '20' : '5'), 'repeat', 1)

const image = { go: 'zappaz-go:bench', lite: 'zappaz-lite:bench' }
const run = `zappaz-bench-${process.pid}`
const db = `${run}-pg`
const postgres = 'postgres:17-alpine'
const secret = randomBytes(32).toString('hex')
const files = await mkdtemp(join(tmpdir(), 'zappaz-bench-'))

async function sh(cmd: string[], input?: string): Promise<string> {
  const child = Bun.spawn(cmd, { stdin: input === undefined ? 'ignore' : new Blob([input]), stdout: 'pipe', stderr: 'pipe' })
  const [out, err, code] = await Promise.all([new Response(child.stdout).text(), new Response(child.stderr).text(), child.exited])
  if (code !== 0) throw new Error(`${cmd.slice(0, 4).join(' ')} … exited with ${code}: ${err.trim() || out.trim()}`)
  return out.trim()
}
const docker = (...args: string[]) => sh(['docker', ...args])
const sql = (database: string, query: string) =>
  sh(['docker', 'exec', '-i', db, 'psql', '-U', 'postgres', '-d', database, '-v', 'ON_ERROR_STOP=1', '-qAt'], query)

function limits(): string[] {
  return [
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

async function processes(container: string): Promise<Processes> {
  return parseProcesses(await docker('exec', container, 'sh', '-c', procScript))
}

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
    const once = ['run', '--rm', '--network', run, ...env(app, `template_${app}`)]
    await docker(...once, image[app], ...migrate)
    // Neither app starts without an administrator. Made here, no measured start has to hash a password.
    const admin = ['-e', 'ADMIN_EMAIL=bench@bench.test', '-e', `ADMIN_PASSWORD=${secret}`]
    await docker(...once, ...admin, image[app], ...(app === 'go' ? ['create-admin'] : ['bun', 'run', 'db:create-admin']))
  }
}

async function cleanup() {
  // All of these are ours: the name has the process id. A container that is gone already is fine.
  const ours = (await docker('ps', '-aq', '--filter', `name=^${run}-`)).split('\n').filter(Boolean)
  if (ours.length) await docker('rm', '-f', '-v', ...ours).catch(console.error)
  await docker('network', 'rm', run).catch(console.error)
  await rm(files, { recursive: true, force: true })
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

async function healthy(container: string): Promise<number> {
  const started = JSON.parse(await docker('inspect', container))[0]
  const address = started.NetworkSettings.Networks[run].IPAddress
  // Docker writes the time just before the process starts, on the clock of this machine.
  const since = Date.parse(started.State.StartedAt)
  for (;;) {
    const ok = await fetch(`http://${address}:3001/health`, { signal: AbortSignal.timeout(500) }).then((r) => r.ok, () => false)
    if (ok) return (Date.now() - since) / 1000
    if (Date.now() - since > 60_000) throw new Error(`not healthy after 60 s: ${await docker('logs', '--tail', '20', container)}`)
    await Bun.sleep(2)
  }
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
    await docker('run', '-d', '--name', name, '--network', run, ...limits(), ...env(v.app, `template_${v.app}`), image[v.app], ...v.cmd)
    return { name, seconds: await healthy(name), at: await processes(name) }
  }
  const stop = (name: string) => docker('rm', '-f', '-v', name)
  const results = variants.map((v) => ({
    name: v.name,
    starts: [] as { seconds: number; pssKib: number; rssKib: number }[],
    idle: null as null | (Processes & { idleCpuSeconds: number }),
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
  const [idle] = numbers(opt.idle, 'idle', 0)
  for (const [i, v] of variants.entries()) {
    if (v.cmd.length) continue
    const { name, at } = await start(v)
    await Bun.sleep(idle * 1000)
    const end = await processes(name)
    results[i].idle = { ...end, idleCpuSeconds: end.cpuSeconds - at.cpuSeconds }
    await stop(name)
  }
  const sizes: Record<string, number> = {}
  for (const app of apps) sizes[app] = Number(await sh(['sh', '-c', 'docker save "$1" | gzip | wc -c', 'sh', image[app]]))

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
  const loaded = await processes(name)
  go()
  await expectEvent('warm')
  await sql(database, 'SELECT pg_stat_statements_reset(); CHECKPOINT;')
  const [before, appBefore, dbBefore] = [await counters(database), await processes(name), await processes(db)]
  go()
  const result: ReplayResult = await expectEvent('result')
  const [appAfter, dbAfter, after] = [await processes(name), await processes(db), await counters(database)]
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
    after: appAfter,
    cpuSeconds: appAfter.cpuSeconds - appBefore.cpuSeconds,
    databaseCpuSeconds: dbAfter.cpuSeconds - dbBefore.cpuSeconds,
    statements: after.statements - before.statements,
    walBytes: after.walBytes - before.walBytes,
    databaseBytes: after.databaseBytes - before.databaseBytes,
  }
}

// keptUp says whether the app stored the messages about as fast as they were due. One that did not is overloaded, and
// then its memory says nothing about one more session.
function keptUp(r: { rate: number; sessions: number; messages: number; seconds: number }): boolean {
  return r.rate === 0 || r.seconds <= (r.messages / r.sessions / r.rate) * 1.05 + 1
}

async function replay(save: (part: object) => Promise<void>) {
  const [messages] = whole(opt.messages, 'messages', 1)
  const [warmup] = whole(opt.warmup, 'warmup', 0)
  const sessionCounts = whole(opt.sessions, 'sessions', 1)
  const rates = numbers(opt.rate, 'rate', 0)
  await Bun.write(join(files, 'corpus.jsonl'), await sh([join(root, 'bin/bench/replay'), 'corpus', '--messages', String(warmup + messages)]))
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
          ...[`zappaz-${app}`, String(sessions) + (set.every(keptUp) ? '' : ' (overloaded)'), rate ? String(rate) : 'max'],
          show(0, (r) => r.messages / r.seconds),
          ...[show(1, (r) => r.scheduleMs.p50), show(1, (r) => r.scheduleMs.p99)],
          ...[show(1, (r) => r.loaded.pssKib / 1024), show(1, (r) => r.after.pssKib / 1024), show(1, (r) => r.after.peakKib / 1024)],
          ...[show(2, (r) => (r.cpuSeconds * 1000) / r.messages), show(2, (r) => (r.databaseCpuSeconds * 1000) / r.messages)],
          ...[show(1, (r) => r.statements / r.messages), show(1, (r) => r.walBytes / r.messages / 1024)],
        ]
      }),
    ),
  )
  const header = [
    ...['App', 'Sessions', 'Rate for each', 'Messages/s', 'p50 ms', 'p99 ms', 'MiB before', 'MiB after', 'MiB peak'],
    ...['App CPU ms/message', 'Database CPU ms/message', 'SQL/message', 'WAL KiB/message'],
  ]
  console.log(table(header, rows))
  // At the highest speed, the memory depends on the load and not on the number of sessions.
  for (const app of apps)
    for (const rate of rates.filter((r) => r > 0)) {
      const set = runs.filter((r) => r.app === app && r.rate === rate && keptUp(r))
      const before = slope(set.map((r) => ({ x: r.sessions, y: r.loaded.pssKib })))
      const after = slope(set.map((r) => ({ x: r.sessions, y: r.after.pssKib })))
      if (before === null || after === null) continue
      console.log(`\nzappaz-${app}, rate ${rate}: each added session takes ${before.toFixed(0)} KiB before and ${after.toFixed(0)} KiB after the messages`)
    }
}

let failed = false
const stopEarly = () => void cleanup().finally(() => process.exit(130))
process.on('SIGINT', stopEarly)
process.on('SIGTERM', stopEarly)
try {
  const about = await environment()
  await setup()
  const out = opt.out
  if (out) await mkdir(dirname(resolve(out)), { recursive: true })
  // replay saves after every run, so that a failure after hours does not lose the runs before it.
  const save = async (part: object) => {
    if (out) await Bun.write(out, `${JSON.stringify({ command, environment: about, ...part }, null, 2)}\n`)
  }
  await (command === 'footprint' ? footprint(save) : replay(save))
} catch (error) {
  failed = true
  console.error(error instanceof Error ? error.message : error)
} finally {
  await cleanup()
}
process.exit(failed ? 1 : 0)
