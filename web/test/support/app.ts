import { join } from 'node:path'
import { tempDir } from './tmp'

export const csp = "default-src 'self'; base-uri 'self'; object-src 'none'; frame-ancestors 'none'; form-action 'self'; script-src 'self' 'wasm-unsafe-eval'; script-src-attr 'none'; style-src 'self' 'unsafe-inline'; img-src 'self' https: data: blob:; font-src 'self' data:; worker-src 'self' blob:; media-src 'self' blob: data:; frame-src https://www.youtube.com https://www.youtube-nocookie.com; connect-src 'self'"

/** Production build in a temporary directory. The React Compiler runs there, and Bun.build skips it. */
export async function buildApp() {
  const output = await tempDir('app-build')
  const build = Bun.spawn([process.execPath, './node_modules/vite/bin/vite.js', 'build', '--outDir', output, '--emptyOutDir'], { stdout: 'pipe', stderr: 'pipe' })
  const [stdout, stderr, code] = await Promise.all([new Response(build.stdout).text(), new Response(build.stderr).text(), build.exited])
  if (code) throw new Error(`Build failed: ${stdout}\n${stderr}`)
  return output
}

/** A file of the build, or the page of the app for any other path. */
export async function appFile(output: string, pathname: string) {
  const file = Bun.file(join(output, pathname))
  return pathname !== '/' && await file.exists() ? file : Bun.file(join(output, 'index.html'))
}

const createdAt = '2026-03-04T15:06:07.000Z'
export const appUser = { id: 'u1', email: 'maria@example.com', name: 'Maria', lastName: 'Silva', phone: '5511999999999', role: 'ADMIN', createdAt }
const config = { signatureEnabled: true, signatureName: 'Maria', syncFullHistory: false, messageOnCall: '', rejectCalls: true, ignoreGroups: false, markOnlineOnConnect: false }
const session = { id: 's1', displayName: 'Store', status: 'open', jid: '5511999999999@s.whatsapp.net', profilePictureUrl: null, enabled: true, archived: false, userId: 'u1', config }
const webhook = { id: 'w1', url: 'https://example.com/hook', enabled: true, createdAt, events: { call: true }, waSessionId: 's1', headers: {}, secret: null, displayName: 'CRM' }
const log = { id: 'l1', url: webhook.url, event: 'messages.update', payload: { list: [1, 2], one: { a: 1 } }, response: { status: 200, data: 'ok', headers: {} }, createdAt, webhookId: 'w1', sessionId: 's1', webhookDisplayName: 'CRM' }
const key = { id: 'k1', name: 'Integra', start: 'zappaz_AbC', enabled: true, expiresAt: null, createdAt, lastRequest: null, permissions: { global: ['sessions'] }, metadata: { scope: 'global' } }
const aiConnection = { id: 'a1', provider: 'openrouter', baseUrl: null, keyHint: '9f2c', model: 'anthropic/claude-haiku-5.5', translates: true, transcriptionModel: 'openai/gpt-transcribe', transcribes: true, needsKey: false, createdAt, updatedAt: createdAt }
const page = <T>(data: T[], total = data.length) => ({ status: 'success', data, page: 1, pageSize: 25, total })

const replies: Record<string, unknown> = {
  'GET /api/auth/get-session': { session: {}, user: appUser },
  'GET /api/auth/api-key/list': { apiKeys: [key, { ...key, id: 'k2', name: 'Old', expiresAt: createdAt }], total: 2 },
  'GET /api/auth/oauth/request': { app: { name: 'ChatGPT', host: 'chatgpt.com', company: 'OpenAI' }, user: appUser, sessions: [{ id: 's1', displayName: 'Store', jid: null }] },
  'GET /api/auth/oauth/list': { connections: [{ id: 'c1', app: { name: 'ChatGPT', host: 'chatgpt.com', company: 'OpenAI' }, sessionId: 's1', displayName: 'Store', jid: null, createdAt, lastUsedAt: createdAt }] },
  'GET /api/auth/admin/list-users': { users: [appUser, { ...appUser, id: 'u2', name: 'Ana', role: 'USER' }], total: 1234 },
  'GET /api/ai/connections': { status: 'success', data: [aiConnection, { ...aiConnection, id: 'a2', provider: 'compatible', baseUrl: 'https://ai.example.com/v1', keyHint: '', model: 'small', translates: false, transcriptionModel: 'voice', transcribes: false, needsKey: true }] },
  'GET /api/v1/session': page([session, { ...session, id: 's2', displayName: 'Support', status: 'close' }]),
  'GET /api/v1/session/s1': session,
  'GET /api/v1/session/s1/webhook': page([webhook]),
  'GET /api/v1/session/s1/webhook/w1/logs': page([log, { ...log, id: 'l2', response: null }], 1234),
  'GET /api/v1/session/s1/send-message-history': { total: 1234, data: { '2026-03-04': Array(1200).fill({}), '2026-03-05': Array(34).fill({}) } },
}

export type ApiRequest = { path: string; body: Record<string, unknown> }

/** Serves a build with a signed-in administrator and a little data. Other writes succeed and are recorded. */
export function serveApp(output: string) {
  const requests: ApiRequest[] = []
  const server = Bun.serve({
    port: 0,
    hostname: '127.0.0.1',
    async fetch(request) {
      const { pathname } = new URL(request.url)
      if (pathname.startsWith('/api/')) {
        if (request.method !== 'GET') {
          requests.push({ path: pathname, body: await request.json().catch(() => ({})) as Record<string, unknown> })
          return Response.json({ status: 'success', data: {} })
        }
        const reply = replies[`GET ${pathname}`]
        return reply ? Response.json(reply) : new Response('not found', { status: 404 })
      }
      return new Response(await appFile(output, pathname), { headers: { 'Content-Security-Policy': csp } })
    },
  })
  return { origin: server.url.origin, requests, stop: () => server.stop(true) }
}
