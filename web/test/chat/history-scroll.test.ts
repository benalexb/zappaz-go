import { expect, test } from 'bun:test'
import { readFile, rm, writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import { chrome, devToolsPort } from '../support/chrome'
import { tempDir } from '../support/tmp'

test.skipIf(!chrome).each(['history-scroll-fixture', 'conversation-scroll-fixture', 'reply-scroll-fixture', 'phone-history-fixture', 'phone-page-fixture'])('%s scroll behavior', async (fixture) => {
  if (!chrome) throw new Error('google-chrome is required')
  const dir = await tempDir('history-scroll')
  try {
    const build = await Bun.build({ development: true, entrypoints: [`./test/chat/${fixture}.tsx`], target: 'browser', outdir: dir, naming: '[name].[ext]' })
    expect(build.success).toBe(true)
    const script = await readFile(join(dir, `${fixture}.js`), 'utf8')
    const html = join(dir, 'fixture.html')
    await writeFile(html, `<html><head><meta charset="utf-8"><style>.hidden { display: none !important } .sr-only { position: absolute } section[aria-label^="Histórico de "] { height: 200px; overflow-y: auto; overflow-anchor: none } li { min-height: 45px }</style></head><body><div id="root"></div><script type="module">${script.replaceAll('</script', '<\\/script')}</script></body></html>`)
    const browser = Bun.spawn([chrome, '--headless', '--no-sandbox', '--disable-gpu', '--disable-background-networking', '--no-proxy-server', '--remote-debugging-port=0', `--user-data-dir=${dir}/chrome`, `file://${html}`], { stdout: 'ignore', stderr: 'ignore' })
    try {
      const port = await devToolsPort(join(dir, 'chrome'))
      let target: { webSocketDebuggerUrl: string } | undefined
      for (let i = 0; i < 100 && !target; i++) {
        const response = await fetch(`http://127.0.0.1:${port}/json/list`)
        const pages = await response.json() as { type: string; url: string; webSocketDebuggerUrl: string }[]
        target = pages.find(page => page.type === 'page' && page.url.startsWith('file:'))
        if (!target) await Bun.sleep(50)
      }
      if (!target) throw new Error('Chrome fixture page unavailable')
      const socket = new WebSocket(target.webSocketDebuggerUrl)
      const result = await new Promise<string>((resolve, reject) => {
        const timeout = setTimeout(() => reject(new Error('Browser fixture timed out')), 15000)
        // /json/list shows the file URL before the document commits, so the
        // first evaluate can land in the initial blank document and die with it.
        let attempt = 0
        const evaluate = () => socket.send(JSON.stringify({ id: ++attempt, method: 'Runtime.evaluate', params: { expression: `new Promise(resolve => { const timer = setInterval(() => { const text = document.body.textContent; if (text === 'ok' || text.startsWith('FAIL:')) { clearInterval(timer); resolve(text) } }, 20) })`, awaitPromise: true, returnByValue: true } }))
        socket.addEventListener('open', evaluate)
        socket.addEventListener('message', event => {
          const response = JSON.parse(String(event.data)) as { id?: number; result?: { result?: { value?: string } }; error?: { message: string } }
          if (response.id !== attempt) return
          if (response.error?.message === 'Execution context was destroyed.' && attempt < 5) return evaluate()
          clearTimeout(timeout)
          if (response.error) reject(new Error(response.error.message))
          else resolve(response.result?.result?.value ?? 'missing result')
        })
        socket.addEventListener('error', () => { clearTimeout(timeout); reject(new Error('Chrome debugging connection failed')) })
      })
      socket.close()
      expect(result).toBe('ok')
    } finally {
      browser.kill()
      await browser.exited
    }
  } finally { await rm(dir, { recursive: true, force: true }) }
}, 30000)
