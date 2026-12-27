import { expect, test } from 'bun:test'
import { tmpdir } from 'node:os'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('../../', import.meta.url))
const fixture = fileURLToPath(new URL('./message-delete-fixture.ts', import.meta.url))

test('a failed message deletion says whether the server refused it or it is not confirmed', async () => {
  const child = Bun.spawn([Bun.which('bun')!, '--no-env-file', '--tsconfig-override', `${root}tsconfig.app.json`, fixture], { cwd: tmpdir(), env: { PATH: Bun.env.PATH, HOME: tmpdir(), NODE_ENV: 'test' }, stdout: 'pipe', stderr: 'pipe' })
  const [stderr, exitCode] = await Promise.all([new Response(child.stderr).text(), child.exited])
  expect({ exitCode, stderr }).toEqual({ exitCode: 0, stderr: '' })
})
