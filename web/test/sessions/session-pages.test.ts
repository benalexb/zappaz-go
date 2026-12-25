import { expect, test } from 'bun:test'
import { fileURLToPath } from 'node:url'
import { tmpdir } from 'node:os'

test('the session lists read every page', async () => {
  const root = fileURLToPath(new URL('../../', import.meta.url))
  const fixture = fileURLToPath(new URL('./session-pages-fixture.ts', import.meta.url))
  const bun = Bun.which('bun')
  if (!bun) throw new Error('Bun executable not found')
  const child = Bun.spawn(
    [bun, '--no-env-file', '--tsconfig-override', `${root}tsconfig.app.json`, fixture],
    {
      cwd: tmpdir(),
      env: { PATH: Bun.env.PATH, HOME: tmpdir(), NODE_ENV: 'test' },
      stdout: 'pipe',
      stderr: 'pipe',
    },
  )
  const [stdout, stderr, exitCode] = await Promise.all([
    new Response(child.stdout).text(),
    new Response(child.stderr).text(),
    child.exited,
  ])
  expect({ exitCode, stdout: exitCode ? stdout : '', stderr: exitCode ? stderr : '' }).toEqual({
    exitCode: 0,
    stdout: '',
    stderr: '',
  })
})
