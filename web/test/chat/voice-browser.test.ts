import { expect, test } from 'bun:test'
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import { isolatedMediaSrcScript } from '../chrome-media'
import { join } from 'node:path'

const chrome = Bun.which('google-chrome')
test.skipIf(!chrome)('voice recorder browser lifecycle', async () => {
  if (!chrome) throw new Error('google-chrome required')
  const dir = await mkdtemp('/tmp/opencode/voice-')
  try {
    const build = await Bun.build({ entrypoints: ['./test/chat/voice-browser-fixture.tsx'], target: 'browser', outdir: dir, naming: 'fixture.[ext]' })
    expect(build.success).toBe(true)
    const script = await readFile(join(dir, 'fixture.js'), 'utf8')
    const html = join(dir, 'fixture.html')
    await writeFile(html, `<html><head>${isolatedMediaSrcScript}</head><body><script type="module">${script.replaceAll('</script', '<\\/script')}</script></body></html>`)
    const browser = Bun.spawn([chrome, '--headless', '--no-sandbox', '--disable-gpu', '--disable-background-networking', '--no-proxy-server', '--virtual-time-budget=20000', '--dump-dom', `file://${html}`], { stdout: 'pipe', stderr: 'pipe' })
    const [output, errors, code] = await Promise.all([new Response(browser.stdout).text(), new Response(browser.stderr).text(), browser.exited])
    expect({ code, errors: code ? errors : '' }).toEqual({ code: 0, errors: '' })
    const match = output.match(/<body\b[^>]*>(.*?)<\/body>/s)
    if (!match?.[1]) throw new Error(`Missing results: ${output}`)
    const results = JSON.parse(match[1]) as { name: string; ok: boolean; error?: string }[]
    expect(results.filter(result => !result.ok)).toEqual([])
    expect(results).toHaveLength(10)
  } finally { await rm(dir, { recursive: true, force: true }) }
}, 60000)
