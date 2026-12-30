import { expect, test } from 'bun:test'
import { resolve } from 'node:path'
import type { BunPlugin } from 'bun'
import { openBrowser } from '../support/browser'
import { chrome } from '../support/chrome'

// The app gets this build through the aliases in vite.config.ts, which Bun does not read.
const legacy = './node_modules/pdfjs-dist/legacy/build'
const legacyPdf: BunPlugin = {
  name: 'legacy-pdf',
  setup: (build) => void build.onResolve({ filter: /^pdfjs-dist$/ }, () => ({ path: resolve(`${legacy}/pdf.mjs`) })),
}

test.skipIf(!chrome)('a PDF page and its text show when its hidden and visible reports arrive in one call, also in a browser that cannot loop over a stream', async () => {
  const build = await Bun.build({ development: true, entrypoints: ['./test/chat/pdf-page-browser-fixture.tsx'], target: 'browser', plugins: [legacyPdf] })
  expect(build.success).toBe(true)
  const script = (await build.outputs[0].text()).replaceAll('</script', '<\\/script')
  const page = `<!doctype html><html><head><meta charset="utf-8"></head><body><div id="root"></div><script type="module">${script}</script></body></html>`
  const server = Bun.serve({
    port: 0,
    hostname: '127.0.0.1',
    fetch: (request) =>
      new URL(request.url).pathname.endsWith('/pdf.worker.min.mjs')
        ? new Response(Bun.file(`${legacy}/pdf.worker.min.mjs`))
        : new Response(page, { headers: { 'Content-Type': 'text/html; charset=utf-8' } }),
  })
  const browser = await openBrowser()
  try {
    await browser.command('Page.addScriptToEvaluateOnNewDocument', { source: 'delete ReadableStream.prototype[Symbol.asyncIterator]; delete ReadableStream.prototype.values' })
    await browser.command('Page.navigate', { url: server.url.href })
    await browser.until(`!!document.querySelector('[data-pdf-page="1"] canvas')`)
    await browser.until(`document.querySelector('.textLayer')?.textContent === 'Order 4711'`)
  } finally {
    await browser.close()
    await server.stop(true)
  }
}, 60000)
