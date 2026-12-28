import { expect, test } from 'bun:test'
import { readFile, rm, writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import { chrome } from '../support/chrome'
import { tempDir } from '../support/tmp'

test.skipIf(!chrome)(
  'chat session picker switches sessions and preserves chat state appropriately',
  async () => {
    if (!chrome) throw new Error('google-chrome is required')
    const dir = await tempDir('chat-session-picker')
    try {
      const build = await Bun.build({
        development: true,
        entrypoints: ['./test/chat/chat-session-picker-browser-fixture.tsx'],
        target: 'browser',
        outdir: dir,
        naming: 'fixture.js',
      })
      expect(build.success).toBe(true)
      const script = await readFile(join(dir, 'fixture.js'), 'utf8')
      const html = join(dir, 'fixture.html')
      await writeFile(
        html,
        `<html><head><meta charset="utf-8"></head><body><div id="root"></div><script type="module">${script.replaceAll('</script', '<\\/script')}</script></body></html>`,
      )
      const browser = Bun.spawn(
        [
          chrome,
          '--headless',
          '--no-sandbox',
          '--disable-gpu',
          '--disable-background-networking',
          '--no-proxy-server',
          '--virtual-time-budget=5000',
          '--dump-dom',
          `file://${html}`,
        ],
        { stdout: 'pipe', stderr: 'pipe' },
      )
      const [output, errors, code] = await Promise.all([
        new Response(browser.stdout).text(),
        new Response(browser.stderr).text(),
        browser.exited,
      ])
      expect({ code, errors: code ? errors : '' }).toEqual({ code: 0, errors: '' })
      const match = output.match(/<body[^>]*>(.*?)<\/body>/s)
      if (!match?.[1]) throw new Error(`Missing browser result: ${output}`)
      const results = JSON.parse(match[1]) as { name: string; ok: boolean; error?: string }[]
      expect(results).toHaveLength(6)
      expect(results.filter((result) => !result.ok)).toEqual([])
    } finally {
      await rm(dir, { recursive: true, force: true })
    }
  },
  30000,
)
