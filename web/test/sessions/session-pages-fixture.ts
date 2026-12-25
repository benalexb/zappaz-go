import '../support/pt-br'
import { mock } from 'bun:test'
import { strict as assert } from 'node:assert'

const active = Array.from({ length: 250 }, (_, i) => ({ id: `active-${i}` }))
const archived = Array.from({ length: 100 }, (_, i) => ({ id: `archived-${i}` }))
let paths: string[] = []
mock.module('../../src/lib/api-client.ts', () => ({
  request: async (path: string) => {
    paths.push(path)
    const query = new URL(path, 'http://localhost').searchParams
    const rows = query.get('archived') === 'true' ? archived : active
    const page = Number(query.get('page'))
    const size = Number(query.get('pageSize'))
    return {
      status: 'success',
      data: rows.slice((page - 1) * size, page * size),
      page: String(page),
      pageSize: String(size),
      total: rows.length,
    }
  },
}))
const { getSessions } = await import('../../src/services/session.ts')
const { getApiKeySessions } = await import('../../src/services/api-keys.ts')

assert.deepEqual((await getSessions()).data, active)
assert.deepEqual(paths, [
  '/api/v1/session?archived=false&page=1&pageSize=100',
  '/api/v1/session?archived=false&page=2&pageSize=100',
  '/api/v1/session?archived=false&page=3&pageSize=100',
])

paths = []
assert.deepEqual(await getApiKeySessions(), [...active, ...archived])
// 100 archived sessions fill one page exactly, so there is no request for a second one.
assert.equal(paths.filter((path) => path.includes('archived=true')).length, 1)
