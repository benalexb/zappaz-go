import { expect, test } from 'bun:test'
import { fileURLToPath } from 'node:url'
import { tmpdir } from 'node:os'

test('logs subscribe before fetching and merge live and reconnect snapshots without duplicates', async () => {
  const root = fileURLToPath(new URL('../../', import.meta.url))
  const fixture = fileURLToPath(new URL('./logs-fixture.ts', import.meta.url))
  const child = Bun.spawn(
    [process.execPath, '--no-env-file', '--tsconfig-override', `${root}tsconfig.app.json`, fixture],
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
