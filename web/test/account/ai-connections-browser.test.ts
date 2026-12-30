import { afterAll, beforeAll, beforeEach, expect, test } from 'bun:test'
import { rm } from 'node:fs/promises'
import type { AiConnection } from '../../src/lib/ai-connections'
import { appFile, appUser, buildApp, csp } from '../support/app'
import { openBrowser } from '../support/browser'
import { chrome } from '../support/chrome'

const secret = 'sk-or-v1-abcdefgh1234'
const router: AiConnection = { id: 'a1', provider: 'openrouter', baseUrl: null, keyHint: '9f2c', model: 'anthropic/claude-haiku-5.5', translates: true, needsKey: false }
const openai: AiConnection = { ...router, id: 'a2', provider: 'openai', keyHint: 'z1y2', model: 'gpt-6-luna', translates: false }

type Call = { method: string; path: string; body: unknown }

let output = ''
let server: ReturnType<typeof Bun.serve>
let connections: AiConnection[] = []
let fails: Record<string, { status: number; code: string }> = {}
let hold: Promise<void> | undefined
let calls: Call[] = []

/** Answers as the server does, and remembers every change. */
async function reply(method: string, path: string, body: Record<string, any> | null) {
  const failure = fails[`${method} ${path}`]
  const [, id, action] = path.match(/^\/api\/ai\/connections(?:\/([^/]+))?(?:\/(test))?$/) ?? []
  if (method !== 'GET') calls.push({ method, path, body })
  if (failure) return Response.json({ message: 'technical text', code: failure.code }, { status: failure.status })
  if (method === 'POST' && action) await hold
  else if (method === 'POST')
    connections = [...connections, { id: `new${connections.length}`, provider: body!.provider, baseUrl: body!.baseUrl ?? null, keyHint: body!.apiKey.slice(-4), model: body!.model, translates: !connections.length, needsKey: false }]
  else if (method === 'DELETE') connections = connections.filter((item) => item.id !== id)
  else if (method === 'PATCH')
    connections = connections.map((item) => item.id === id
      ? { ...item, ...(body!.model && { model: body!.model }), ...(body!.apiKey && { keyHint: body!.apiKey.slice(-4), needsKey: false }), ...(body!.translates && { translates: true }) }
      : { ...item, translates: body!.translates ? false : item.translates })
  return Response.json({ status: 'success', data: method === 'GET' ? connections : { connectionId: id } })
}

beforeAll(async () => {
  if (!chrome) return
  output = await buildApp()
  server = Bun.serve({
    port: 0,
    hostname: '127.0.0.1',
    async fetch(req) {
      const { pathname } = new URL(req.url)
      if (pathname.startsWith('/api/ai/')) return reply(req.method, pathname, await req.json().catch(() => null))
      if (pathname === '/api/auth/get-session') return Response.json({ session: {}, user: appUser })
      if (pathname === '/api/v1/session') return Response.json({ status: 'success', data: [], page: 1, pageSize: 25, total: 0 })
      if (pathname.startsWith('/api/')) return new Response('not found', { status: 404 })
      return new Response(await appFile(output, pathname), { headers: { 'Content-Security-Policy': csp } })
    },
  })
}, 60000)

afterAll(async () => {
  server?.stop(true)
  if (output) await rm(output, { recursive: true, force: true })
})

beforeEach(() => {
  connections = []
  fails = {}
  hold = undefined
  calls = []
})

async function open(width = 1280) {
  const page = await openBrowser()
  const section = `document.querySelector('section[aria-labelledby="ai-title"]')`
  const dialog = `document.querySelector('[role="dialog"]')`
  /** The enabled button with this text or label: in the dialog when one is open. */
  const button = (name: string) => `[...(${dialog} ?? ${section})?.querySelectorAll('button') ?? []].find((item) => !item.disabled && !item.matches(':disabled') && [item.textContent, item.getAttribute('aria-label')].includes(${JSON.stringify(name)}))`
  const input = (name: string) => `${dialog}?.querySelector('input[name="${name}"]')`
  const sees = (text: string) => page.until(`!!document.body && document.body.innerText.includes(${JSON.stringify(text)})`)
  const press = async (name: string) => {
    await page.until(`!!${button(name)}`)
    await page.evaluate(`(${button(name)}.click(), true)`)
  }
  await page.command('Page.enable')
  await page.command('Emulation.setDeviceMetricsOverride', { width, height: 900, deviceScaleFactor: 1, mobile: width < 600 })
  await page.command('Emulation.setUserAgentOverride', { userAgent: 'zappaz-test Chrome', acceptLanguage: 'en' })
  await page.command('Page.navigate', { url: `${server.url.origin}/account` })
  await page.until(`!!${section}`)
  return {
    ...page,
    section,
    sees,
    press,
    value: (name: string) => page.evaluate<string | undefined>(`${input(name)}?.value`),
    closed: () => page.until(`!${dialog}`),
    enabled: (name: string) => page.evaluate<boolean>(`!!${button(name)}`),
    fill: async (name: string, value: string) => {
      await page.until(`!!${input(name)}`)
      await page.evaluate(`(() => {
        const input = ${input(name)};
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, ${JSON.stringify(value)});
        input.dispatchEvent(new Event('input', { bubbles: true }));
        return true })()`)
    },
    chooseProvider: async (name: string) => {
      await page.until(`!!${dialog}?.querySelector('[role="combobox"]')`)
      await page.evaluate(`(${dialog}.querySelector('[role="combobox"]').dispatchEvent(new PointerEvent('pointerdown', { button: 0, pointerType: 'mouse', bubbles: true })), true)`)
      const option = `[...document.querySelectorAll('[role="option"]')].find((item) => item.textContent === ${JSON.stringify(name)})`
      await page.until(`!!${option}`)
      await page.evaluate(`(${option}.click(), true)`)
      await page.until(`!document.querySelector('[role="option"]')`)
    },
  }
}

test.skipIf(!chrome)('a person adds a provider with the suggested model and tests it', async () => {
  const page = await open()
  try {
    await page.sees('No AI provider connected yet.')
    await page.press('Add provider')
    await page.sees('the provider charges you. Zappaz neither measures nor limits what you spend.')
    expect(await page.value('model')).toBe('anthropic/claude-haiku-5.5')
    await page.chooseProvider('Anthropic')
    expect(await page.value('model')).toBe('claude-haiku-5-5')
    await page.chooseProvider('OpenAI')
    expect(await page.value('model')).toBe('gpt-6-luna')
    // Not a password for the browser to save, and still not readable on the screen.
    expect(await page.evaluate(`(({ type, autocomplete }) => [type, autocomplete])(document.querySelector('input[name="apiKey"]'))`)).toEqual(['text', 'off'])
    expect(await page.evaluate(`getComputedStyle(document.querySelector('input[name="apiKey"]')).webkitTextSecurity`)).toBe('disc')

    await page.press('Add')
    await page.sees('Enter the API key.')
    expect(calls).toEqual([])
    await page.fill('apiKey', ` ${secret} `)
    fails = { 'POST /api/ai/connections': { status: 429, code: 'AI_CONNECTION_LIMIT_REACHED' } }
    await page.press('Add')
    await page.sees('You have reached the limit of 20 AI providers. Remove one first.')
    expect(await page.value('apiKey')).toBe(` ${secret} `)
    fails = {}
    await page.press('Add')
    await page.closed()
    await page.sees('AI provider added.')
    await page.sees('Key ending in 1234')
    await page.sees('Used for translation')
    expect(calls.at(-1)).toEqual({ method: 'POST', path: '/api/ai/connections', body: { provider: 'openai', apiKey: secret, model: 'gpt-6-luna' } })
    expect(await page.evaluate(`document.documentElement.innerHTML.includes(${JSON.stringify(secret)})`)).toBe(false)

    let answer = () => {}
    hold = new Promise((resolve) => { answer = resolve })
    await page.press('Test OpenAI (gpt-6-luna)')
    await page.sees('Testing…')
    expect(await page.enabled('Test OpenAI (gpt-6-luna)')).toBe(false)
    answer()
    await page.sees('OpenAI answered with the model gpt-6-luna. The connection works.')
    expect(await page.enabled('Test OpenAI (gpt-6-luna)')).toBe(true)
  } finally { await page.close() }
}, 30000)

test.skipIf(!chrome)('another service needs a public address and a model', async () => {
  const page = await open()
  try {
    await page.press('Add provider')
    await page.chooseProvider('Other, compatible with OpenAI')
    await page.sees('A model on your own computer or on the local network does not work.')
    expect(await page.value('model')).toBe('')
    await page.fill('baseUrl', 'http://localhost:11434/v1')
    await page.press('Add')
    await page.sees('Enter an address that starts with https://')
    await page.sees('Enter the API key.')
    await page.sees('Enter the model.')
    expect(calls).toEqual([])

    await page.fill('baseUrl', 'https://10.0.0.1/v1')
    await page.fill('apiKey', secret)
    await page.fill('model', 'small')
    fails = { 'POST /api/ai/connections': { status: 400, code: 'AI_ADDRESS_NOT_PERMITTED' } }
    await page.press('Add')
    await page.sees('This address is not public.')
    fails = {}
    await page.fill('baseUrl', 'https://ai.example.com/v1')
    await page.press('Add')
    await page.closed()
    await page.sees('https://ai.example.com/v1')
    expect(calls.at(-1)?.body).toEqual({ provider: 'compatible', apiKey: secret, model: 'small', baseUrl: 'https://ai.example.com/v1' })
  } finally { await page.close() }
}, 30000)

test.skipIf(!chrome)('a person chooses which provider translates, changes one and removes one', async () => {
  connections = [router, openai]
  // The size of a small phone.
  const page = await open(320)
  const chosen = () => page.evaluate(`[...${page.section}.querySelectorAll('li')].filter((item) => item.innerText.includes('Used for translation')).map((item) => item.querySelector('h3').textContent)`)
  try {
    await page.sees('Key ending in z1y2')
    expect(await page.evaluate('document.documentElement.scrollWidth <= innerWidth')).toBe(true)
    expect(await chosen()).toEqual(['OpenRouter'])
    await page.press('Use OpenAI (gpt-6-luna) for translation')
    await page.until(`!!${page.section}.querySelector('button[aria-label^="Use OpenRouter"]')`)
    expect(await chosen()).toEqual(['OpenAI'])
    expect(calls).toEqual([{ method: 'PATCH', path: '/api/ai/connections/a2', body: { translates: true } }])

    // Only what changed is sent, and saving without a change sends nothing.
    calls = []
    await page.press('Edit OpenAI (gpt-6-luna)')
    await page.press('Save')
    await page.closed()
    expect(calls).toEqual([])
    await page.press('Edit OpenAI (gpt-6-luna)')
    await page.fill('model', 'gpt-6.1-terra')
    await page.press('Save')
    await page.closed()
    await page.sees('gpt-6.1-terra')
    await page.press('Edit OpenAI (gpt-6.1-terra)')
    await page.fill('apiKey', secret)
    await page.press('Cancel')
    await page.closed()
    await page.press('Edit OpenAI (gpt-6.1-terra)')
    await page.until(`!!document.querySelector('[role="dialog"] input[name="apiKey"]')`)
    expect(await page.value('apiKey')).toBe('')
    await page.fill('apiKey', secret)
    await page.press('Save')
    await page.closed()
    await page.sees('Key ending in 1234')
    expect(calls.map(({ body }) => body)).toEqual([{ model: 'gpt-6.1-terra' }, { apiKey: secret }])

    calls = []
    await page.press('Remove OpenAI (gpt-6.1-terra)')
    await page.sees('Translation stops until you choose another provider.')
    await page.press('Cancel')
    await page.closed()
    expect(calls).toEqual([])
    await page.press('Remove OpenAI (gpt-6.1-terra)')
    fails = { 'DELETE /api/ai/connections/a2': { status: 500, code: 'OTHER' } }
    await page.press('Remove')
    await page.sees('Could not remove the AI provider.')
    fails = {}
    await page.press('Remove')
    await page.closed()
    await page.sees('None of these providers is chosen for translation.')
    expect(await page.evaluate(`${page.section}.innerText.includes('gpt-6.1-terra')`)).toBe(false)
  } finally { await page.close() }
}, 30000)

test.skipIf(!chrome)('a failed test says what to do, and an unreadable key has to be entered again', async () => {
  connections = [router, { ...openai, needsKey: true }]
  const page = await open()
  try {
    for (const [code, status, text] of [
      ['AI_KEY_REFUSED', 400, 'The provider did not accept the key.'],
      ['AI_NO_CREDIT', 400, 'no credit left'],
      ['AI_UNAVAILABLE', 502, 'The provider did not give a usable answer.'],
      ['OTHER', 500, 'Could not test the connection.'],
    ] as const) {
      fails = { 'POST /api/ai/connections/a1/test': { status, code } }
      await page.press('Test OpenRouter (anthropic/claude-haiku-5.5)')
      await page.sees(text)
    }
    expect(await page.evaluate(`document.body.innerText.includes('technical text')`)).toBe(false)

    await page.sees('The server can no longer read this key, because its secret changed.')
    expect(await page.enabled('Test OpenAI (gpt-6-luna)')).toBe(false)
    await page.press('Edit OpenAI (gpt-6-luna)')
    await page.press('Save')
    await page.sees('Enter the API key.')
    await page.fill('apiKey', secret)
    await page.press('Save')
    await page.closed()
    await page.until(`!${page.section}.innerText.includes('can no longer read')`)
    expect(await page.enabled('Test OpenAI (gpt-6-luna)')).toBe(true)

    // Removed in another window: the list follows.
    connections = [router]
    fails = { 'POST /api/ai/connections/a2/test': { status: 404, code: 'AI_CONNECTION_NOT_FOUND' } }
    await page.press('Test OpenAI (gpt-6-luna)')
    await page.sees('This AI provider is no longer connected.')
    await page.until(`${page.section}.querySelectorAll('li').length === 1`)
  } finally { await page.close() }
}, 30000)

test.skipIf(!chrome)('a list that does not load can be loaded again', async () => {
  fails = { 'GET /api/ai/connections': { status: 500, code: 'OTHER' } }
  const page = await open()
  try {
    await page.sees('Could not load the AI providers.')
    expect(await page.enabled('Add provider')).toBe(false)
    fails = {}
    await page.press('Try again')
    await page.sees('No AI provider connected yet.')
  } finally { await page.close() }
}, 30000)
