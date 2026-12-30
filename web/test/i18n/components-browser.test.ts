import { expect, test } from 'bun:test'
import { openBrowser } from '../support/browser'
import { chrome } from '../support/chrome'

// Always reports that an update is waiting.
const serviceWorker: Bun.BunPlugin = {
  name: 'service-worker',
  setup(builder) {
    builder.onResolve({ filter: /^virtual:pwa-register\/react$/ }, () => ({ path: 'worker', namespace: 'stub' }))
    builder.onLoad({ filter: /.*/, namespace: 'stub' }, () => ({
      loader: 'js',
      contents: `import { useState } from 'react'
        const updateServiceWorker = async () => {}
        export const useRegisterSW = () => ({ needRefresh: useState(true), updateServiceWorker })`,
      resolveDir: import.meta.dir,
    }))
  },
}

test.skipIf(!chrome).each([
  ['an open update notice changes language in place and stays dismissed', 'update-prompt-fixture.tsx'],
  ['a form translates the errors of its schema and keeps the others', 'form-fixture.tsx'],
  ['copying a message without text copies what the screen shows', 'copy-message-fixture.tsx'],
  ['a form marks the fields that the server rejected', 'server-issues-fixture.tsx'],
])('%s', async (_, fixture) => {
  const build = await Bun.build({ development: true, entrypoints: [`./test/i18n/${fixture}`], target: 'browser', plugins: [serviceWorker] })
  expect(build.success).toBe(true)
  const script = (await build.outputs[0].text()).replaceAll('</script', '<\\/script')
  const page = `<!doctype html><html><head><meta charset="utf-8"></head><body><div id="root"></div><script type="module">${script}</script></body></html>`
  const server = Bun.serve({ port: 0, hostname: '127.0.0.1', fetch: () => new Response(page, { headers: { 'Content-Type': 'text/html; charset=utf-8' } }) })
  const browser = await openBrowser()
  try {
    await browser.command('Page.navigate', { url: server.url.href })
    await browser.until(`/^(ok$|FAIL)/.test(document.body?.textContent ?? '')`)
    expect(await browser.evaluate<string>('document.body.textContent')).toBe('ok')
  } finally {
    await browser.close()
    await server.stop(true)
  }
}, 60000)
