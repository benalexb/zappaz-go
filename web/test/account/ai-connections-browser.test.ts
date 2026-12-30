import { afterAll, beforeAll, beforeEach, expect, test } from 'bun:test'
import { rm } from 'node:fs/promises'
import type { AiConnection } from '../../src/lib/ai-connections'
import { appFile, appUser, buildApp, csp } from '../support/app'
import { openBrowser } from '../support/browser'
import { chrome } from '../support/chrome'

const secret = 'sk-or-v1-abcdefgh1234'
const router: AiConnection = { id: 'a1', provider: 'openrouter', baseUrl: null, keyHint: '9f2c', model: 'anthropic/claude-haiku-5.5', translates: true, transcriptionModel: 'openai/gpt-transcribe', transcribes: true, needsKey: false }
const openai: AiConnection = { ...router, id: 'a2', provider: 'openai', keyHint: 'z1y2', model: 'gpt-6-luna', translates: false, transcriptionModel: 'gpt-transcribe', transcribes: false }

type Call = { method: string; path: string; body: unknown }

let output = ''
let server: ReturnType<typeof Bun.serve>
let connections: AiConnection[] = []
/** What fails, and the connections that are left then, as after a change in another window. */
let fails: Record<string, { status: number; code: string; issues?: { path: string }[]; left?: AiConnection[] }> = {}
let hold: Promise<void> | undefined
/** Holds the answer to the next request for the list, which has the connections of now. */
let holdList: Promise<void> | undefined
let signedIn = true
let signInUrl = ''
let calls: Call[] = []

/** Answers as the server does, and remembers every change. */
async function reply(method: string, path: string, body: Record<string, any> | null) {
  const failure = fails[`${method} ${path}`]
  const signIn = path === '/api/ai/openrouter/finish'
  const [, id, action] = path.match(/^\/api\/ai\/connections(?:\/([^/]+))?(?:\/(test))?$/) ?? []
  if (method !== 'GET') {
    calls.push({ method, path, body })
    await hold
  }
  if (method === 'GET' && holdList && !failure) {
    const [data, wait] = [connections, holdList]
    holdList = undefined
    await wait
    return Response.json({ status: 'success', data })
  }
  if (failure?.left) connections = failure.left
  if (failure) return Response.json({ message: 'technical text', code: failure.code, issues: failure.issues }, { status: failure.status })
  if (path === '/api/ai/openrouter/start') return Response.json({ status: 'success', data: { url: signInUrl } })
  // The first connection that can do it is chosen for voice messages.
  const voice = { transcriptionModel: body?.transcriptionModel ?? null, transcribes: !!body?.transcriptionModel && !connections.some((item) => item.transcribes) }
  if (signIn) connections = [...connections, { ...router, ...voice, id: 'or', model: body!.model, translates: !connections.length }]
  else if (method === 'POST' && !action)
    connections = [...connections, { id: `new${connections.length}`, provider: body!.provider, baseUrl: body!.baseUrl ?? null, keyHint: body!.apiKey.slice(-4), model: body!.model, translates: !connections.length, ...voice, needsKey: false }]
  else if (method === 'DELETE') connections = connections.filter((item) => item.id !== id)
  else if (method === 'PATCH')
    connections = connections.map((item) => item.id === id
      ? { ...item, ...(body!.transcriptionModel !== undefined && { transcriptionModel: body!.transcriptionModel, transcribes: item.transcribes && !!body!.transcriptionModel }), ...(body!.transcribes && { transcribes: true }), ...(body!.model && { model: body!.model }), ...(body!.apiKey && { keyHint: body!.apiKey.slice(-4), needsKey: false }), ...(body!.translates && { translates: true }) }
      : { ...item, translates: body!.translates ? false : item.translates, transcribes: body!.transcribes ? false : item.transcribes })
  return Response.json({ status: 'success', data: method === 'GET' ? connections : { connectionId: id } })
}

beforeAll(async () => {
  if (!chrome) return
  output = await buildApp()
  server = Bun.serve({
    port: 0,
    hostname: '127.0.0.1',
    // Longer than the page waits, or an answer that is held back would end as a failure.
    idleTimeout: 60,
    async fetch(req) {
      const { pathname } = new URL(req.url)
      if (pathname.startsWith('/api/ai/')) return reply(req.method, pathname, await req.json().catch(() => null))
      if (pathname === '/api/auth/get-session') return Response.json({ session: {}, user: appUser })
      if (pathname === '/api/auth/sign-in/email') {
        signedIn = true
        return Response.json({ redirect: false, user: appUser })
      }
      if (pathname === '/api/v1/session' && !signedIn) return Response.json({ message: 'x' }, { status: 401 })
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
  holdList = undefined
  calls = []
  signedIn = true
  // It never loads, because the browser of the test reaches no other server.
  signInUrl = 'https://openrouter.invalid/auth?state=s1'
})

/** Keeps the answers to every change back until the returned function is called. */
function holdAnswers() {
  let release = () => {}
  hold = new Promise((resolve) => { release = () => { hold = undefined; resolve() } })
  return release
}

async function open(width = 1280, path = '/account', ready = '') {
  const page = await openBrowser()
  const section = `document.querySelector('section[aria-labelledby="ai-title"]')`
  const dialog = `document.querySelector('[role="dialog"]')`
  /** The enabled button with this text or label: in the dialog when one is open. */
  const button = (name: string) => `[...(${dialog} ?? ${section})?.querySelectorAll('button') ?? []].find((item) => !item.disabled && !item.matches(':disabled') && item.getAttribute('aria-disabled') !== 'true' && [item.textContent, item.getAttribute('aria-label')].includes(${JSON.stringify(name)}))`
  const input = (name: string) => `${dialog}?.querySelector('input[name="${name}"]')`
  const sees = (text: string) => page.until(`!!document.body && document.body.innerText.includes(${JSON.stringify(text)})`)
  const press = async (name: string) => {
    await page.until(`!!${button(name)}`)
    await page.evaluate(`(${button(name)}.click(), true)`)
  }
  await page.command('Page.enable')
  await page.command('Emulation.setDeviceMetricsOverride', { width, height: 900, deviceScaleFactor: 1, mobile: width < 600 })
  await page.command('Emulation.setUserAgentOverride', { userAgent: 'zappaz-test Chrome', acceptLanguage: 'en' })
  await page.command('Page.navigate', { url: `${server.url.origin}${path}` })
  await page.until(ready || `!!${section}`)
  return {
    ...page,
    section,
    sees,
    press,
    /** The text or the label of the button that has the focus. */
    focused: (name: string) => page.until(`[document.activeElement.textContent, document.activeElement.getAttribute('aria-label')].includes(${JSON.stringify(name)})`),
    listOf: (length: number) => page.until(`${section}.querySelectorAll('li').length === ${length}`),
    /** The fields that are marked as wrong. */
    refused: () => page.evaluate<string[]>(`[...${dialog}.querySelectorAll('input[aria-invalid="true"]')].map((input) => input.name)`),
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
    await page.sees('The provider charges you. Zappaz neither measures nor limits what you spend.')
    expect(await page.value('model')).toBe('anthropic/claude-haiku-5.5')
    expect(await page.value('transcriptionModel')).toBe('openai/gpt-transcribe')
    await page.chooseProvider('Anthropic')
    expect(await page.value('model')).toBe('claude-haiku-5-5')
    // It has no model for voice messages.
    expect(await page.value('transcriptionModel')).toBeUndefined()
    await page.chooseProvider('OpenAI')
    expect(await page.value('model')).toBe('gpt-6-luna')
    expect(await page.value('transcriptionModel')).toBe('gpt-transcribe')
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
    await page.sees('Chosen for translation')
    await page.sees('Chosen for voice messages')
    expect(calls.at(-1)).toEqual({ method: 'POST', path: '/api/ai/connections', body: { provider: 'openai', apiKey: secret, model: 'gpt-6-luna', transcriptionModel: 'gpt-transcribe' } })
    expect(await page.evaluate(`document.documentElement.innerHTML.includes(${JSON.stringify(secret)})`)).toBe(false)

    await page.focused('Add provider')

    const answer = holdAnswers()
    await page.evaluate(`(${page.section}.querySelector('button[aria-label^="Test"]').focus(), true)`)
    await page.press('Test OpenAI (gpt-6-luna, …1234)')
    await page.until(`${page.section}.querySelector('span[role="status"]').textContent === 'Testing…'`)
    // The button keeps the focus, but does not start a second test.
    await page.focused('Testing…')
    await page.evaluate('(document.activeElement.click(), true)')
    answer()
    await page.sees('OpenAI answered with the model gpt-6-luna. The connection works.')
    await page.focused('Test OpenAI (gpt-6-luna, …1234)')
    expect(await page.enabled('Test OpenAI (gpt-6-luna, …1234)')).toBe(true)
    expect(calls.filter(({ path }) => path.endsWith('/test'))).toHaveLength(1)
  } finally { await page.close() }
}, 30000)

test.skipIf(!chrome)('another service needs a public address and a model', async () => {
  const page = await open()
  try {
    await page.press('Add provider')
    await page.chooseProvider('Other, compatible with OpenAI')
    await page.sees('A model on your own computer or on the local network does not work.')
    expect(await page.value('model')).toBe('')
    expect(await page.value('transcriptionModel')).toBe('')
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
    // It goes by its host, because "Other, compatible with OpenAI" does not fit into a sentence.
    await page.press('Test ai.example.com (small, …1234)')
    await page.sees('ai.example.com answered with the model small.')
    await page.press('Edit ai.example.com (small, …1234)')
    await page.sees('Edit ai.example.com')
    await page.press('Cancel')
    await page.closed()
    await page.press('Remove ai.example.com (small, …1234)')
    await page.sees('Zappaz deletes the key of ai.example.com (small, …1234).')
    expect(await page.evaluate(`document.body.innerText.includes('Other, compatible')`)).toBe(false)
    expect(calls.at(-2)?.body).toEqual({ provider: 'compatible', apiKey: secret, model: 'small', transcriptionModel: null, baseUrl: 'https://ai.example.com/v1' })
  } finally { await page.close() }
}, 30000)

test.skipIf(!chrome)('a person chooses which provider translates, changes one and removes one', async () => {
  connections = [router, openai]
  // The size of a small phone.
  const page = await open(320)
  const chosen = () => page.evaluate(`[...${page.section}.querySelectorAll('li')].filter((item) => item.innerText.includes('Chosen for translation')).map((item) => item.querySelector('h3').textContent)`)
  try {
    await page.sees('Key ending in z1y2')
    expect(await page.evaluate('document.documentElement.scrollWidth <= innerWidth')).toBe(true)
    expect(await chosen()).toEqual(['OpenRouter'])
    await page.press('Use for translation: OpenAI (gpt-6-luna, …z1y2)')
    await page.until(`!!${page.section}.querySelector('button[aria-label^="Use for translation: OpenRouter"]')`)
    expect(await chosen()).toEqual(['OpenAI'])
    expect(calls).toEqual([{ method: 'PATCH', path: '/api/ai/connections/a2', body: { translates: true } }])

    // Only what changed is sent, and saving without a change sends nothing.
    calls = []
    await page.press('Edit OpenAI (gpt-6-luna, …z1y2)')
    await page.press('Save')
    await page.closed()
    expect(calls).toEqual([])
    await page.press('Edit OpenAI (gpt-6-luna, …z1y2)')
    await page.fill('model', 'gpt-6.1-terra')
    await page.press('Save')
    await page.closed()
    await page.sees('gpt-6.1-terra')
    await page.press('Edit OpenAI (gpt-6.1-terra, …z1y2)')
    await page.fill('apiKey', secret)
    await page.press('Cancel')
    await page.closed()
    await page.press('Edit OpenAI (gpt-6.1-terra, …z1y2)')
    await page.until(`!!document.querySelector('[role="dialog"] input[name="apiKey"]')`)
    expect(await page.value('apiKey')).toBe('')
    await page.fill('apiKey', secret)
    await page.press('Save')
    await page.closed()
    await page.sees('Key ending in 1234')
    expect(calls.map(({ body }) => body)).toEqual([{ model: 'gpt-6.1-terra' }, { apiKey: secret }])

    calls = []
    await page.press('Remove OpenAI (gpt-6.1-terra, …1234)')
    await page.sees('No provider is chosen for translation then, until you choose another.')
    await page.press('Cancel')
    await page.closed()
    await page.focused('Remove OpenAI (gpt-6.1-terra, …1234)')
    expect(calls).toEqual([])
    await page.press('Remove OpenAI (gpt-6.1-terra, …1234)')
    fails = { 'DELETE /api/ai/connections/a2': { status: 500, code: 'OTHER' } }
    await page.press('Remove')
    await page.sees('Could not remove the AI provider.')
    fails = {}
    await page.press('Remove')
    await page.closed()
    // The button that opened the dialog is gone.
    await page.focused('Add provider')
    await page.sees('None of these providers is chosen for translation.')
    expect(await page.evaluate(`${page.section}.innerText.includes('gpt-6.1-terra')`)).toBe(false)
  } finally { await page.close() }
}, 30000)

test.skipIf(!chrome)('a person chooses which provider gets the voice messages', async () => {
  const anthropic: AiConnection = { ...openai, id: 'a3', provider: 'anthropic', keyHint: 'x1x1', model: 'claude-haiku-5-5', transcriptionModel: null }
  connections = [router, openai, anthropic]
  // The size of a small phone.
  const page = await open(320)
  const chosen = () => page.evaluate(`[...${page.section}.querySelectorAll('li')].filter((item) => item.innerText.includes('Chosen for voice messages')).map((item) => item.querySelector('h3').textContent)`)
  const edit = 'Edit OpenAI (gpt-6-luna, …z1y2)'
  try {
    await page.sees('Key ending in x1x1')
    expect(await page.evaluate('document.documentElement.scrollWidth <= innerWidth')).toBe(true)
    expect(await chosen()).toEqual(['OpenRouter'])
    // Only a provider with a model for them can be chosen.
    expect(await page.evaluate(`[...${page.section}.querySelectorAll('button[aria-label^="Use for voice messages"]')].map((item) => item.getAttribute('aria-label'))`)).toEqual(['Use for voice messages: OpenAI (gpt-transcribe, …z1y2)'])
    await page.press('Use for voice messages: OpenAI (gpt-transcribe, …z1y2)')
    await page.until(`!!${page.section}.querySelector('button[aria-label^="Use for voice messages: OpenRouter"]')`)
    expect(await chosen()).toEqual(['OpenAI'])
    expect(calls).toEqual([{ method: 'PATCH', path: '/api/ai/connections/a2', body: { transcribes: true } }])

    calls = []
    await page.press(edit)
    await page.fill('transcriptionModel', 'two words')
    await page.press('Save')
    await page.sees('The name of the model cannot contain spaces')
    expect(await page.refused()).toEqual(['transcriptionModel'])
    await page.fill('transcriptionModel', 'gpt-transcribe-2')
    await page.press('Save')
    await page.closed()
    await page.sees('gpt-transcribe-2')
    expect(await chosen()).toEqual(['OpenAI'])

    await page.press('Remove OpenAI (gpt-6-luna, …z1y2)')
    await page.sees('No provider is chosen for voice messages then, until you choose another.')
    expect(await page.evaluate(`document.body.innerText.includes('No provider is chosen for translation then')`)).toBe(false)
    await page.press('Cancel')
    await page.closed()

    // Without a model, it is no longer the one for voice messages.
    await page.press(edit)
    await page.fill('transcriptionModel', '')
    await page.press('Save')
    await page.closed()
    await page.sees('None of these providers is chosen for voice messages.')
    expect(await chosen()).toEqual([])
    expect(calls.map(({ body }) => body)).toEqual([{ transcriptionModel: 'gpt-transcribe-2' }, { transcriptionModel: null }])

    // The one that has no model can still be edited, and gets none.
    calls = []
    await page.press('Edit Anthropic (claude-haiku-5-5, …x1x1)')
    await page.until(`!!document.querySelector('[role="dialog"] input[name="model"]')`)
    expect(await page.value('transcriptionModel')).toBeUndefined()
    await page.fill('model', 'claude-sonnet-5-5')
    await page.press('Save')
    await page.closed()
    expect(calls.map(({ body }) => body)).toEqual([{ model: 'claude-sonnet-5-5' }])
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
      await page.press('Test OpenRouter (anthropic/claude-haiku-5.5, …9f2c)')
      await page.sees(text)
    }
    expect(await page.evaluate(`document.body.innerText.includes('technical text')`)).toBe(false)

    await page.sees('The server can no longer read this key, because its secret changed.')
    expect(await page.enabled('Test OpenAI (gpt-6-luna, …z1y2)')).toBe(false)
    await page.press('Edit OpenAI (gpt-6-luna, …z1y2)')
    await page.press('Save')
    await page.sees('Enter the API key.')
    await page.fill('apiKey', secret)
    await page.press('Save')
    await page.closed()
    await page.until(`!${page.section}.innerText.includes('can no longer read')`)
    expect(await page.enabled('Test OpenAI (gpt-6-luna, …1234)')).toBe(true)

    // Removed in another window: the list follows.
    connections = [router]
    fails = { 'POST /api/ai/connections/a2/test': { status: 404, code: 'AI_CONNECTION_NOT_FOUND' } }
    await page.press('Test OpenAI (gpt-6-luna, …1234)')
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

// After every failure, the list shows what the server has.
const gone = { status: 404, code: 'AI_CONNECTION_NOT_FOUND', left: [router] }

test.skipIf(!chrome)('choosing a provider can fail', async () => {
  connections = [router, openai]
  const use = 'Use for translation: OpenAI (gpt-6-luna, …z1y2)'
  const page = await open()
  try {
    fails = { 'PATCH /api/ai/connections/a2': { status: 500, code: 'OTHER' } }
    await page.press(use)
    await page.sees('Could not update the AI provider.')
    fails = { 'PATCH /api/ai/connections/a2': gone }
    await page.press(use)
    await page.sees('This AI provider is no longer connected.')
    await page.listOf(1)
  } finally { await page.close() }
}, 30000)

test.skipIf(!chrome)('saving a change can fail, also because of one field', async () => {
  connections = [router, openai]
  fails = { 'PATCH /api/ai/connections/a1': { status: 400, code: 'VALIDATION_ERROR', issues: [{ path: 'model' }], left: [router] } }
  const page = await open()
  try {
    await page.press('Edit OpenRouter (anthropic/claude-haiku-5.5, …9f2c)')
    await page.fill('model', 'new')
    await page.press('Save')
    await page.sees('The server did not accept this value.')
    expect(await page.refused()).toEqual(['model'])
    await page.until(`!!document.querySelector('[data-sonner-toast][data-type="error"]')`)
    await page.listOf(1)
    expect(await page.value('model')).toBe('new')
  } finally { await page.close() }
}, 30000)

test.skipIf(!chrome)('adding a provider can fail because of one field', async () => {
  connections = [router]
  fails = { 'POST /api/ai/connections': { status: 400, code: 'VALIDATION_ERROR', issues: [{ path: 'apiKey' }], left: [router, openai] } }
  const page = await open()
  try {
    await page.press('Add provider')
    await page.fill('apiKey', secret)
    await page.press('Add')
    await page.sees('The server did not accept this value.')
    expect(await page.refused()).toEqual(['apiKey'])
    await page.listOf(2)
  } finally { await page.close() }
}, 30000)

test.skipIf(!chrome)('removing a provider can fail', async () => {
  connections = [router, openai]
  fails = { 'DELETE /api/ai/connections/a2': gone }
  const page = await open()
  try {
    await page.press('Remove OpenAI (gpt-6-luna, …z1y2)')
    await page.press('Remove')
    await page.sees('This AI provider is no longer connected.')
    await page.listOf(1)
  } finally { await page.close() }
}, 30000)

test.skipIf(!chrome)('nothing is sent twice or interrupted while a change runs', async () => {
  connections = [router, openai]
  const page = await open()
  // A dialog that closes stays in the page until its animation ends.
  const dialogOpen = () => page.evaluate<boolean>(`!!document.querySelector('[role="dialog"][data-state="open"]')`)
  const escape = async () => {
    for (const type of ['keyDown', 'keyUp']) await page.command('Input.dispatchKeyEvent', { type, key: 'Escape', code: 'Escape', windowsVirtualKeyCode: 27 })
    await Bun.sleep(100)
  }
  /** Presses a button of the dialog, and then tries to press it again and to close the dialog. */
  const insist = async (name: string, pending: string) => {
    calls = []
    const answer = holdAnswers()
    await page.press(name)
    await page.sees(pending)
    expect(await page.enabled(pending)).toBe(false)
    expect(await page.enabled('Cancel')).toBe(false)
    await page.evaluate(`([...document.querySelectorAll('[role="dialog"] button')].find((item) => item.textContent === ${JSON.stringify(pending)}).click(), true)`)
    await escape()
    expect(await dialogOpen()).toBe(true)
    answer()
    await page.closed()
    expect(calls).toHaveLength(1)
  }
  try {
    const answer = holdAnswers()
    const use = 'Use for translation: OpenAI (gpt-6-luna, …z1y2)'
    await page.press(use)
    await page.until(`${page.section}.querySelector('button[aria-label^="Use for"]').disabled`)
    await page.evaluate(`(${page.section}.querySelector('button[aria-label^="Use for"]').click(), true)`)
    answer()
    await page.until(`!!${page.section}.querySelector('button[aria-label^="Use for translation: OpenRouter"]:not(:disabled)')`)
    expect(calls).toHaveLength(1)

    await page.press('Add provider')
    await page.fill('apiKey', secret)
    await insist('Add', 'Adding…')
    await page.press('Edit OpenAI (gpt-6-luna, …z1y2)')
    await page.fill('model', 'new')
    await insist('Save', 'Saving…')
    await page.press('Remove OpenAI (new, …z1y2)')
    await insist('Remove', 'Removing…')

    // Escape does close it when nothing runs.
    await page.press('Add provider')
    await page.until(`!!document.querySelector('[role="dialog"]')`)
    await escape()
    await page.closed()
  } finally { await page.close() }
}, 30000)

/** Whether a person sees this text without scrolling. */
const inView = (text: string) => `[...document.querySelectorAll('main *')].some((item) => {
  const { top, bottom, height } = item.getBoundingClientRect()
  return [...item.childNodes].some((node) => node.nodeType === 3 && node.data.includes(${JSON.stringify(text)})) && height > 0 && top >= 0 && bottom <= innerHeight })`

test.skipIf(!chrome)('OpenRouter opens in the same tab, after the notice', async () => {
  const page = await open()
  try {
    await page.sees('No AI provider connected yet.')
    // Only the way back from OpenRouter goes to the section.
    expect(await page.evaluate('[scrollY, document.activeElement.tagName]')).toEqual([0, 'BODY'])
    const describedBy = `document.getElementById([...${page.section}.querySelectorAll('button')].find((item) => item.textContent === 'Connect with OpenRouter').getAttribute('aria-describedby')).textContent`
    expect(await page.evaluate(describedBy)).toContain('and charges you. Zappaz neither measures nor limits what you spend.')
    fails = { 'POST /api/ai/openrouter/start': { status: 409, code: 'AI_CONNECTION_LIMIT_REACHED' } }
    await page.press('Connect with OpenRouter')
    await page.sees('You have reached the limit of 20 AI providers. Remove one first.')
    fails = {}
    signInUrl = 'http://openrouter.invalid/auth'
    await page.press('Connect with OpenRouter')
    await page.sees('Could not connect OpenRouter.')

    signInUrl = 'https://openrouter.invalid/auth?state=s1'
    calls = []
    // OpenRouter has nothing to show yet, so the browser stays on the page.
    await page.command('Fetch.enable', { patterns: [{ urlPattern: 'https://openrouter.invalid/*' }] })
    // The test does not wait as long as the page does.
    await page.evaluate('(((later) => { window.setTimeout = (run, ms, ...rest) => later(run, ms === 10_000 ? window.leavingTime : ms, ...rest) })(window.setTimeout), true)')
    for (const [time, back] of [[60_000, `dispatchEvent(new Event('pageshow'))`], [1500, 'true']] as const) {
      const before = calls.length
      const answer = holdAnswers()
      await page.evaluate(`(window.leavingTime = ${time}, [...${page.section}.querySelectorAll('button')].find((item) => item.textContent === 'Connect with OpenRouter').focus(), true)`)
      await page.press('Connect with OpenRouter')
      for (const wait of [answer, () => {}]) {
        await page.focused('Opening OpenRouter…')
        await page.evaluate('(document.activeElement.click(), true)')
        // Chrome takes the focus from a disabled button a moment later.
        await Bun.sleep(300)
        await page.focused('Opening OpenRouter…')
        wait()
        await Bun.sleep(300)
      }
      expect(calls).toHaveLength(before + 1)
      // The person comes back to the same page, or stops the browser.
      await page.evaluate(back)
      await page.until(`!!${page.section} && document.activeElement.textContent === 'Connect with OpenRouter'`)
      expect(await page.enabled('Connect with OpenRouter')).toBe(true)
    }
    await page.command('Fetch.disable')
    await page.press('Connect with OpenRouter')
    // While the browser changes the page, it answers no command.
    const visited = () => page.command('Page.getNavigationHistory').then(JSON.stringify, () => '')
    for (const end = Date.now() + 5000; !(await visited()).includes(signInUrl); await Bun.sleep(20))
      if (Date.now() > end) throw new Error('the browser did not go to OpenRouter')
    expect(calls).toHaveLength(3)
  } finally { await page.close() }
}, 30000)

const finished = [{ method: 'POST', path: '/api/ai/openrouter/finish', body: { code: 'c0de', state: 's1', model: 'anthropic/claude-haiku-5.5', transcriptionModel: 'openai/gpt-transcribe' } }]

test.skipIf(!chrome)('the way back from OpenRouter connects it', async () => {
  const answer = holdAnswers()
  // The first list is on its way for longer than the exchange takes.
  let answerList = () => {}
  holdList = new Promise((resolve) => { answerList = resolve })
  const page = await open(390, '/account/openrouter?code=c0de&state=s1')
  try {
    await page.until(inView('Connecting OpenRouter…'))
    await page.focused('AI providers')
    // The code is neither in the address nor behind the back button.
    expect(await page.evaluate('location.pathname + location.search')).toBe('/account')
    const { entries } = await page.command('Page.getNavigationHistory') as unknown as { entries: { url: string }[] }
    expect(entries.map(({ url }) => url)).toEqual(['about:blank', `${server.url.origin}/account`])
    // A reload does not go to the section again.
    await page.until('!history.state?.usr')
    answer()
    await page.sees('OpenRouter connected.')
    await page.listOf(1)
    answerList()
    await page.sees('Chosen for translation')
    expect(await page.enabled('Connect with OpenRouter')).toBe(true)
    expect(calls).toEqual(finished)
  } finally { await page.close() }

  // With the list already there, the button waits for the exchange.
  calls = []
  const again = holdAnswers()
  const other = await open(1280, '/account/openrouter?code=c0de&state=s1')
  try {
    await other.listOf(1)
    await other.until(inView('Connecting OpenRouter…'))
    expect(await other.enabled('Add provider')).toBe(true)
    expect(await other.enabled('Connect with OpenRouter')).toBe(false)
    await other.evaluate(`([...${other.section}.querySelectorAll('button')].find((item) => item.textContent === 'Connect with OpenRouter').click(), true)`)
    again()
    await other.listOf(2)
    expect(calls).toEqual(finished)
  } finally { await other.close() }
}, 30000)

test.skipIf(!chrome)('a login that ended at OpenRouter does not lose the way back', async () => {
  for (const [path, end] of [['/account/openrouter?code=c0de&state=s1', '/account'], ['/account', '/sessions']] as const) {
    signedIn = false
    calls = []
    const page = await open(1280, path, `!!document.querySelector('input[type="password"]')`)
    try {
      expect(await page.evaluate('location.pathname + location.search')).toBe('/sign-in')
      expect(calls).toEqual([])
      await page.evaluate(`(() => {
        for (const [type, value] of [['email', 'maria@example.com'], ['password', 'password1']]) {
          const input = document.querySelector('input[type="' + type + '"]')
          Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, value)
          input.dispatchEvent(new Event('input', { bubbles: true }))
        }
        document.querySelector('button[type="submit"]').click()
        return true })()`)
      await page.until(`location.pathname === '${end}'`)
      if (end === '/sessions') continue
      await page.sees('OpenRouter connected.')
      await page.until(`!!${page.section}`)
      await page.listOf(1)
      expect(calls).toEqual(finished)
      // Nothing behind the page has the code.
      const { entries } = await page.command('Page.getNavigationHistory') as unknown as { entries: { url: string }[] }
      expect(entries.map(({ url }) => url)).toEqual(['about:blank', `${server.url.origin}/account`])
    } finally { await page.close() }
  }
}, 40000)

test.skipIf(!chrome)('a cancelled or expired return from OpenRouter says so and connects nothing', async () => {
  for (const query of ['?error=access_denied', '?code=c0de']) {
    const cancelled = await open(390, `/account/openrouter${query}`)
    try {
      await cancelled.sees('OpenRouter was not connected.')
      expect(await cancelled.evaluate('location.pathname + location.search')).toBe('/account')
      expect(calls).toEqual([])
      // Something shows until the account page is there.
      await cancelled.command('Page.addScriptToEvaluateOnNewDocument', { source: `new MutationObserver(() => { window.waited ||= !!document.querySelector('[aria-label="Connecting OpenRouter…"]') }).observe(document, { childList: true, subtree: true })` })
      await cancelled.command('Page.navigate', { url: `${server.url.origin}/account/openrouter${query}` })
      await cancelled.until(`window.waited && !!${cancelled.section}`)
    } finally { await cancelled.close() }
  }

  fails = { 'POST /api/ai/openrouter/finish': { status: 409, code: 'AI_SIGN_IN_EXPIRED' } }
  const expired = await open(390, '/account/openrouter?code=c0de&state=old')
  try {
    await expired.sees('OpenRouter no longer accepts this sign-in. Click “Connect with OpenRouter” again.')
    await expired.sees('No AI provider connected yet.')
    await expired.until(inView('No AI provider connected yet.'))
    expect(await expired.enabled('Connect with OpenRouter')).toBe(true)
  } finally { await expired.close() }
}, 30000)

test.skipIf(!chrome)('a change waits for its own list, also when something else loads the list', async () => {
  connections = [router, openai]
  const page = await open()
  try {
    const use = 'Use for translation: OpenAI (gpt-6-luna, …z1y2)'
    await page.listOf(2)
    const lists = [() => {}, () => {}]
    const holdNext = (index: number) => { holdList = new Promise((resolve) => { lists[index] = resolve }) }
    holdNext(0)
    await page.press(use)
    for (const end = Date.now() + 5000; holdList; await Bun.sleep(20))
      if (Date.now() > end) throw new Error('the list was not loaded')
    holdNext(1)
    fails = { 'POST /api/ai/connections/a1/test': { status: 400, code: 'AI_KEY_REFUSED' } }
    await page.press('Test OpenRouter (anthropic/claude-haiku-5.5, …9f2c)')
    for (const end = Date.now() + 5000; holdList; await Bun.sleep(20))
      if (Date.now() > end) throw new Error('the list was not loaded again')
    await Bun.sleep(300)
    expect(await page.enabled(use)).toBe(false)
    for (const answer of lists) answer()
    await page.until(`!!${page.section}.querySelector('button[aria-label^="Use for translation: OpenRouter"]:not(:disabled)')`)
  } finally { await page.close() }
}, 30000)

test.skipIf(!chrome)('an unreadable key of OpenRouter can come from the button again', async () => {
  connections = [{ ...router, needsKey: true }, { ...openai, needsKey: true }]
  const page = await open()
  try {
    await page.sees('Edit the connection and enter a key, or remove it and connect with OpenRouter again.')
    await page.sees('Edit the connection and enter the key again.')
  } finally { await page.close() }
}, 30000)
