import { expect, test } from 'bun:test'
import { openBrowser } from '../support/browser'
import { chrome } from '../support/chrome'

test.skipIf(!chrome)('a PDF page shows when its hidden and visible reports arrive in one call', async () => {
  const build = await Bun.build({ development: true, entrypoints: ['./test/chat/pdf-page-browser-fixture.tsx'], target: 'browser' })
  expect(build.success).toBe(true)
  const script = (await build.outputs[0].text()).replaceAll('</script', '<\\/script')
  const page = `<!doctype html><html><head><meta charset="utf-8"></head><body><div id="root"></div><script type="module">${script}</script></body></html>`
  const server = Bun.serve({
    port: 0,
    hostname: '127.0.0.1',
    fetch: (request) =>
      new URL(request.url).pathname.endsWith('/pdf.worker.min.mjs')
        ? new Response(Bun.file('./node_modules/pdfjs-dist/build/pdf.worker.min.mjs'))
        : new Response(page, { headers: { 'Content-Type': 'text/html; charset=utf-8' } }),
  })
  const browser = await openBrowser()
  try {
    await browser.command('Page.navigate', { url: server.url.href })
    await browser.until(`!!document.querySelector('[data-pdf-page="1"] canvas')`)
  } finally {
    await browser.close()
    await server.stop(true)
  }
}, 60000)
