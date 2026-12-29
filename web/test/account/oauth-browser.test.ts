import { afterAll, beforeAll, beforeEach, expect, test } from 'bun:test'
import { rm } from 'node:fs/promises'
import { appFile, appUser, buildApp, csp } from '../support/app'
import { openBrowser } from '../support/browser'
import { chrome } from '../support/chrome'

const claude = { name: 'Claude', host: 'claude.ai', company: 'Anthropic' }
const shop = { id: 's1', displayName: 'Shop', jid: '5511888888888@s.whatsapp.net' }
const unnamed = { id: 's2', displayName: null, jid: '5511999999999:4@s.whatsapp.net' }
const query = '?client_id=x&state=a%20b%261'

let output = ''
let server: ReturnType<typeof Bun.serve>
let signedIn = false
let sessions = [shop, unnamed]
let request: (() => Response) | undefined
let connections: unknown[] = []
let fails: Record<string, number> = {}
let calls: { path: string; search?: string; body?: unknown }[] = []

beforeAll(async () => {
  if (!chrome) return
  output = await buildApp()
  server = Bun.serve({
    port: 0,
    hostname: '127.0.0.1',
    async fetch(req) {
      const { pathname, search } = new URL(req.url)
      if (req.method === 'POST') calls.push({ path: pathname, body: await req.json().catch(() => null) })
      if (fails[pathname]) return Response.json({ message: 'x', code: fails[pathname] === 401 ? 'UNAUTHORIZED' : 'INTERNAL_ERROR' }, { status: fails[pathname] })
      if (pathname === '/api/auth/oauth/request') {
        calls.push({ path: pathname, search })
        return request?.() ?? Response.json({ app: claude, user: signedIn ? appUser : null, sessions: signedIn ? sessions : [] })
      }
      if (pathname === '/api/auth/sign-in/email') { signedIn = true; return Response.json({ redirect: false, user: appUser }) }
      if (pathname === '/api/auth/sign-out') { signedIn = false; return Response.json({ success: true }) }
      if (pathname === '/api/auth/get-session') return Response.json(signedIn ? { session: {}, user: appUser } : null)
      if (pathname === '/api/auth/oauth/authorize') return Response.json({ redirectTo: `${server.url.origin}/callback?code=1` })
      if (pathname === '/api/auth/oauth/list') return Response.json({ connections })
      if (pathname === '/api/auth/oauth/delete') { connections = []; return Response.json({ success: true }) }
      if (pathname === '/api/auth/api-key/list') return Response.json({ apiKeys: [], total: 0 })
      if (pathname === '/api/v1/session') return Response.json({ status: 'success', data: [], page: 1, pageSize: 25, total: 0 })
      if (pathname.startsWith('/api/')) return new Response('not found', { status: 404 })
      if (pathname === '/callback') return new Response('<p>back in the app</p>', { headers: { 'Content-Type': 'text/html' } })
      return new Response(await appFile(output, pathname), { headers: { 'Content-Security-Policy': csp } })
    },
  })
}, 60000)

afterAll(async () => {
  server?.stop(true)
  if (output) await rm(output, { recursive: true, force: true })
})

beforeEach(() => {
  signedIn = false
  sessions = [shop, unnamed]
  request = undefined
  connections = []
  fails = {}
  calls = []
})

const visible = (text: string) => `!!document.body && document.body.innerText.includes(${JSON.stringify(text)})`
const button = (text: string) => `[...document.querySelectorAll('button')].find((item) => item.textContent === ${JSON.stringify(text)})`
const click = (text: string) => `(${button(text)}.click(), true)`
const fill = (name: string, value: string) => `(() => {
  const input = document.querySelector('input[name="${name}"]');
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, ${JSON.stringify(value)});
  input.dispatchEvent(new Event('input', { bubbles: true }));
  return true })()`

async function open(path: string) {
  const page = await openBrowser()
  await page.command('Page.enable')
  // The size of a small phone.
  await page.command('Emulation.setDeviceMetricsOverride', { width: 320, height: 640, deviceScaleFactor: 1, mobile: true })
  await page.command('Emulation.setUserAgentOverride', { userAgent: 'zappaz-test Chrome', acceptLanguage: 'en' })
  // Without a screen, Chrome does not give the window the focus that Allow needs.
  await page.command('Emulation.setFocusEmulationEnabled', { enabled: true })
  await page.command('Page.navigate', { url: `${server.url.origin}${path}` })
  return page
}

const posted = (path: string) => calls.filter((call) => call.path === path).map((call) => call.body)

test.skipIf(!chrome)('a person signs in on the page, chooses a session and goes back to the app', async () => {
  const page = await open(`/oauth/authorize${query}`)
  try {
    await page.until(visible('Connect Claude to Zappaz'))
    await page.until(visible('claude.ai'))
    expect(await page.evaluate(`!!${button('Allow')}`)).toBe(false)
    await page.evaluate(fill('email', 'maria@example.com'))
    await page.evaluate(fill('password', 'password1'))
    await page.evaluate(`(document.querySelector('form').requestSubmit(), true)`)

    // The same address, so the request of the app is still there.
    await page.until(visible('Signed in as maria@example.com'))
    expect(await page.evaluate('document.activeElement.textContent')).toBe('Connect Claude to Zappaz')
    expect(await page.evaluate('location.pathname + location.search')).toBe(`/oauth/authorize${query}`)
    expect(new Set(calls.map((call) => call.search).filter(Boolean))).toEqual(new Set([query]))
    await page.until(visible('sent to Anthropic'))
    await page.until(visible('Continue only if you started this in Claude yourself'))
    expect(await page.evaluate('document.documentElement.scrollWidth <= innerWidth')).toBe(true)

    expect(await page.evaluate(`${button('Allow')}.disabled`)).toBe(true)
    await page.evaluate(`(document.querySelector('#oauth-session').dispatchEvent(new PointerEvent('pointerdown', { button: 0, pointerType: 'mouse', bubbles: true })), true)`)
    await page.until(`[...document.querySelectorAll('[role="option"]')].map((item) => item.textContent).join() === 'Shop · +5511888888888,+5511999999999'`)
    await page.evaluate(`([...document.querySelectorAll('[role="option"]')][1].click(), true)`)
    await page.until(`!${button('Allow')}.disabled`)
    await page.evaluate(click('Allow'))
    await page.until(`location.pathname === '/callback' && location.search === '?code=1'`)
    expect(posted('/api/auth/oauth/authorize')).toEqual([{ query: query.slice(1), sessionId: 's2', allow: true }])
    // The answered request is not in the history, so the back button does not bring it up again.
    const history = await page.command('Page.getNavigationHistory') as unknown as { entries: { url: string }[] }
    expect(history.entries.map(({ url }) => new URL(url).pathname).filter((path) => path !== 'blank')).toEqual(['/callback'])
  } finally { await page.close() }
}, 30000)

test.skipIf(!chrome)('the only session is chosen, and a person can deny or change the account', async () => {
  signedIn = true
  sessions = [shop]
  const page = await open(`/oauth/authorize${query}`)
  try {
    await page.until(`document.querySelector('#oauth-session')?.textContent === 'Shop · +5511888888888' && !${button('Allow')}.disabled`)
    await page.evaluate(click('Use another account'))
    await page.until(`!!document.querySelector('input[name="password"]')`)
    expect(await page.evaluate('location.pathname + location.search')).toBe(`/oauth/authorize${query}`)

    signedIn = true
    await page.command('Page.reload')
    await page.until(`!!${button('Do not allow')}`)
    await page.evaluate(click('Do not allow'))
    await page.until(`location.pathname === '/callback'`)
    expect(posted('/api/auth/oauth/authorize')).toEqual([{ query: query.slice(1), sessionId: '', allow: false }])
  } finally { await page.close() }
}, 30000)

// Another website can close a window over this one between the two clicks of a double click.
test.skipIf(!chrome)('Allow works only after the window has had the focus for a second', async () => {
  signedIn = true
  sessions = [shop]
  const page = await open(`/oauth/authorize${query}`)
  try {
    await page.until(`!!${button('Allow')} && !${button('Allow')}.disabled`)
    await page.evaluate(`(document.hasFocus = () => false, window.dispatchEvent(new Event('blur')), true)`)
    await page.until(`${button('Allow')}.disabled`)
    await Bun.sleep(1200)
    expect(await page.evaluate(`${button('Allow')}.disabled`)).toBe(true)

    // The page notes the time by itself, because this test can be slow.
    const waited = await page.evaluate<number>(`new Promise((resolve) => {
      delete document.hasFocus
      const start = performance.now()
      window.dispatchEvent(new Event('focus'));
      ${button('Allow')}.click();
      const timer = setInterval(() => { if (!${button('Allow')}.disabled) { clearInterval(timer); resolve(performance.now() - start) } }, 5)
    })`)
    expect(waited).toBeGreaterThan(900)
    expect(posted('/api/auth/oauth/authorize')).toEqual([])
  } finally { await page.close() }
}, 30000)

test.skipIf(!chrome)('a failed answer leaves the page usable, and an ended login asks for the password', async () => {
  signedIn = true
  sessions = [shop]
  const page = await open(`/oauth/authorize${query}`)
  try {
    fails = { '/api/auth/oauth/authorize': 500, '/api/auth/oauth/request': 500 }
    const loads = () => calls.filter((call) => call.search).length
    await page.until(`!!document.querySelector('[role="alert"] button')`)
    fails = {}
    await page.evaluate(click('Try again'))
    await page.until(`!!${button('Allow')} && !${button('Allow')}.disabled`)
    fails = { '/api/auth/oauth/authorize': 500 }
    const before = loads()
    await page.evaluate(click('Allow'))
    await page.until(`!!document.querySelector('[data-sonner-toast]')`)
    await page.until(`!${button('Allow')}.disabled`)
    for (let wait = 0; loads() === before && wait < 100; wait++) await Bun.sleep(20)
    expect(loads()).toBeGreaterThan(before)

    // The login ended in another window.
    signedIn = false
    fails = { '/api/auth/oauth/authorize': 401 }
    await page.evaluate(click('Allow'))
    await page.until(`!!document.querySelector('input[name="password"]')`)
    expect(await page.evaluate('location.pathname + location.search')).toBe(`/oauth/authorize${query}`)
  } finally { await page.close() }
}, 30000)

test.skipIf(!chrome)('without a session, an unknown app and a refused request each say what happened', async () => {
  signedIn = true
  sessions = []
  const page = await open(`/oauth/authorize${query}`)
  try {
    await page.until(visible('You have no WhatsApp session to connect'))
    await page.until(`document.querySelector('[role="alert"] a').getAttribute('href') === '/sessions'`)
    expect(await page.evaluate(`!!${button('Allow')}`)).toBe(false)

    request = () => Response.json({ message: 'x', code: 'OAUTH_APP_UNKNOWN' }, { status: 400 })
    await page.command('Page.reload')
    await page.until(visible('This app cannot connect with a sign-in. Use an API key instead'))
    expect(await page.evaluate(`!!document.querySelector('[role="alert"] a[href$="docs/mcp.md"]')`)).toBe(true)

    request = () => Response.json({ redirectTo: `${server.url.origin}/callback?error=invalid_request` })
    await page.command('Page.reload')
    await page.until(`location.pathname === '/callback' && location.search === '?error=invalid_request'`)
  } finally { await page.close() }
}, 30000)

test.skipIf(!chrome)('the API keys page lists the connected apps and disconnects one', async () => {
  signedIn = true
  const createdAt = '2026-03-04T15:06:07.000Z'
  connections = [{ id: 'c1', app: claude, sessionId: 's2', displayName: null, jid: unnamed.jid, createdAt, lastUsedAt: createdAt }]
  const page = await open('/api-keys')
  try {
    await page.until(`!!document.querySelector('button[aria-label="Disconnect Claude from +5511999999999"]')`)
    await page.until(visible(`${server.url.origin}/mcp`))
    await page.evaluate(`(document.querySelector('button[aria-label^="Disconnect Claude"]').click(), true)`)
    await page.until(visible('Claude will lose access to the session “+5511999999999” immediately.'))
    const confirm = `document.querySelector('[role="dialog"] button.bg-destructive, [role="dialog"] [data-variant="destructive"]')`
    fails = { '/api/auth/oauth/delete': 500 }
    await page.evaluate(`(${confirm}.click(), true)`)
    await page.until(`!!document.querySelector('[data-sonner-toast]')`)
    await page.until(`!!${confirm} && !${confirm}.disabled`)
    fails = {}
    await page.evaluate(`(${confirm}.click(), true)`)
    await page.until(visible('No connected apps yet'))
    expect(posted('/api/auth/oauth/delete')).toEqual([{ connectionId: 'c1' }, { connectionId: 'c1' }])

    fails = { '/api/auth/oauth/list': 500 }
    await page.command('Page.reload')
    await page.until(`!!document.querySelector('section[aria-label="Connected apps"] [role="alert"] button')`)
    fails = {}
    await page.evaluate(`(document.querySelector('section[aria-label="Connected apps"] [role="alert"] button').click(), true)`)
    await page.until(visible('No connected apps yet'))
  } finally { await page.close() }
}, 30000)
