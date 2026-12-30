import { expect, test } from 'bun:test'
import { readFile, rm } from 'node:fs/promises'
import { join } from 'node:path'
import { openBrowser } from '../support/browser'
import { chrome } from '../support/chrome'
import { tempDir } from '../support/tmp'

const secret = 'sk-secret-0123456789'
const connection = { id: 'a1', provider: 'openai', baseUrl: null, keyHint: 'z1y2', model: 'gpt-6-luna', translates: true, transcriptionModel: 'gpt-transcribe', transcribes: true, needsKey: false }

test.skipIf(!chrome)('the key of an AI provider does not stay in memory after the dialog closes', async () => {
  const dir = await tempDir('ai-connections')
  let fails = true
  const built = await Bun.build({ development: true, entrypoints: ['./test/account/ai-connections-fixture.tsx'], target: 'browser', outdir: dir, naming: 'fixture.js' })
  expect(built.success).toBe(true)
  const script = await readFile(join(dir, 'fixture.js'))
  const server = Bun.serve({
    port: 0,
    hostname: '127.0.0.1',
    fetch: (req) => {
      const { pathname } = new URL(req.url)
      if (pathname === '/fixture.js') return new Response(script, { headers: { 'Content-Type': 'text/javascript' } })
      if (!pathname.startsWith('/api/')) return new Response('<!doctype html><div id="root"></div><script type="module" src="/fixture.js"></script>', { headers: { 'Content-Type': 'text/html; charset=utf-8' } })
      if (req.method !== 'GET' && fails) return Response.json({ code: 'OTHER' }, { status: 500 })
      return Response.json({ status: 'success', data: req.method === 'GET' ? [connection] : connection })
    },
  })
  const page = await openBrowser()
  const held = () => page.evaluate<string>('heldByMutations()')
  const press = async (name: string) => {
    const button = `[...(document.querySelector('[role="dialog"]') ?? document).querySelectorAll('button')].find((item) => !item.disabled && [item.textContent, item.getAttribute('aria-label')].includes(${JSON.stringify(name)}))`
    await page.until(`!!${button}`)
    await page.evaluate(`(${button}.click(), true)`)
  }
  const enterKey = async (opener: string) => {
    await press(opener)
    const input = `document.querySelector('[role="dialog"] input[name="apiKey"]')`
    await page.until(`!!${input}`)
    await page.evaluate(`(() => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(${input}, ${JSON.stringify(secret)});
      ${input}.dispatchEvent(new Event('input', { bubbles: true }));
      return true })()`)
  }
  try {
    await page.command('Page.navigate', { url: server.url.href })
    for (const [opener, submit] of [['Adicionar provedor', 'Adicionar'], ['Editar OpenAI (gpt-6-luna, …z1y2)', 'Salvar']] as const) {
      // Closed after a failure, when the key is certainly there.
      fails = true
      await enterKey(opener)
      await press(submit)
      await page.until(`heldByMutations().includes('"status":"error"')`)
      expect(await held()).toContain(secret)
      await press('Cancelar')
      await page.until(`!document.querySelector('[role="dialog"]')`)
      expect(await held()).not.toContain(secret)
      // Closed by a success.
      fails = false
      await enterKey(opener)
      await press(submit)
      await page.until(`!document.querySelector('[role="dialog"]')`)
      expect(await held()).not.toContain(secret)
    }
  } finally {
    await page.close()
    server.stop(true)
    await rm(dir, { recursive: true, force: true })
  }
}, 30000)
