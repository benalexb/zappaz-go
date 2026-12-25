import { afterEach, expect, test } from 'bun:test'
import { ApiError } from '../../src/lib/api-error.ts'
import { updateUser } from '../../src/services/auth.ts'
import { authClient, toUser, unwrapAuthResult } from '../../src/lib/auth-client.ts'

const original = globalThis.fetch

afterEach(() => {
  globalThis.fetch = original
})

function stub(handler: (input: RequestInfo | URL, init?: RequestInit) => Response | Promise<Response>) {
  globalThis.fetch = (async (input, init) => handler(input, init)) as typeof fetch
}

test('auth client sends every method with credentials', async () => {
  const calls: Array<{ url: string; init?: RequestInit }> = []
  stub(async (input, init) => {
    calls.push({ url: String(input), init })
    const url = String(input)
    if (url.endsWith('/get-session')) return new Response('null', { status: 200 })
    if (url.includes('/admin/list-users')) return new Response(JSON.stringify({ users: [], total: 0 }), { status: 200 })
    if (url.includes('/api-key/list')) return new Response('[]', { status: 200 })
    if (url.endsWith('/sign-out')) return new Response(JSON.stringify({ success: true }), { status: 200 })
    return new Response(JSON.stringify({ ok: true }), { status: 200 })
  })
  expect((await authClient.getSession()).data).toBeNull()
  await authClient.signIn.email({ email: 'a@example.com', password: 'password1' })
  await authClient.signOut()
  await authClient.updateUser({ name: 'Ada' })
  await authClient.changeEmail({ newEmail: 'b@example.com' })
  await authClient.changePassword({ currentPassword: 'password1', newPassword: 'password2', revokeOtherSessions: true })
  await authClient.apiKey.list({ query: { sortBy: 'createdAt', sortDirection: 'desc' } })
  await authClient.apiKey.create({ name: 'one' })
  await authClient.apiKey.delete({ keyId: 'k' })
  await authClient.admin.listUsers({ query: { limit: 10, offset: 0, filterValue: undefined } })
  await authClient.admin.createUser({ email: 'a@example.com' })
  await authClient.admin.updateUser({ userId: 'u' })
  await authClient.admin.setUserPassword({ userId: 'u', newPassword: 'password2' })
  await authClient.admin.setRole({ userId: 'u', role: 'ADMIN' })
  await authClient.admin.removeUser({ userId: 'u' })

  const urls = calls.map((call) => call.url)
  expect(urls).toEqual([
    '/api/auth/get-session',
    '/api/auth/sign-in/email',
    '/api/auth/sign-out',
    '/api/auth/update-user',
    '/api/auth/change-email',
    '/api/auth/change-password',
    '/api/auth/api-key/list?sortBy=createdAt&sortDirection=desc',
    '/api/auth/api-key/create',
    '/api/auth/api-key/delete',
    '/api/auth/admin/list-users?limit=10&offset=0',
    '/api/auth/admin/create-user',
    '/api/auth/admin/update-user',
    '/api/auth/admin/set-user-password',
    '/api/auth/admin/set-role',
    '/api/auth/admin/remove-user',
  ])
  expect(calls.every((call) => call.init?.credentials === 'same-origin')).toBe(true)
  expect(calls[1]?.init?.method).toBe('POST')
  expect(calls[1]?.init?.body).toBe(JSON.stringify({ email: 'a@example.com', password: 'password1' }))
  expect(new Headers(calls[1]?.init?.headers).get('Content-Type')).toBe('application/json')
  expect(calls[2]?.init?.body).toBeUndefined()
  expect(calls[0]?.init?.method).toBe('GET')
})

test('auth client maps success, errors, empty bodies, and aborts', async () => {
  stub(async () => new Response(JSON.stringify({ message: 'nope', code: 'NOPE' }), { status: 400 }))
  const error = await authClient.signIn.email({ email: 'a@example.com', password: 'x' })
  expect(error.error).toBeInstanceOf(ApiError)
  expect(error.error).toMatchObject({ status: 400, message: 'nope', code: 'NOPE' })
  expect(() => unwrapAuthResult(error)).toThrow('nope')

  // A proxy in front of the server can answer without the server's body.
  for (const body of ['', '<html>Bad gateway</html>']) {
    stub(async () => new Response(body, { status: 502 }))
    const { error } = await authClient.getSession()
    expect(error).toMatchObject({ status: 502, message: '/get-session answered 502', issues: [] })
    expect(error?.code).toBeUndefined()
  }

  stub(async () => new Response('null', { status: 200 }))
  const session = await authClient.getSession()
  expect(() => unwrapAuthResult(session)).toThrow(expect.objectContaining({ status: 401, code: 'UNAUTHORIZED' }))

  const abort = new Error('aborted')
  abort.name = 'AbortError'
  stub(async () => {
    throw abort
  })
  await expect(authClient.getSession()).rejects.toBe(abort)

  const user = toUser({
    id: 'u',
    email: 'a@example.com',
    name: 'Ada',
    lastName: 'Lovelace',
    phone: null,
    role: 'ADMIN',
    createdAt: '2026-12-02T12:00:00.000Z',
  })
  expect(user.firstName).toBe('Ada')
  expect(user.createdAt).toBe('2026-12-02T12:00:00.000Z')
})

test('a profile change with the same email in other letters does not change the email', async () => {
  const user = { id: 'u', email: 'ada@example.com', name: 'Ada', lastName: 'Lovelace', role: 'USER', createdAt: '2026-12-02T12:00:00.000Z' }
  const paths: string[] = []
  stub(async (input) => {
    paths.push(String(input))
    return Response.json(String(input).endsWith('/get-session') ? { session: {}, user } : { status: true })
  })
  const profile = { firstName: 'Ada', lastName: 'Lovelace', phone: null }
  await updateUser({ ...profile, email: 'Ada@Example.com' })
  expect(paths).not.toContain('/api/auth/change-email')
  await updateUser({ ...profile, email: 'countess@example.com' })
  expect(paths).toContain('/api/auth/change-email')
})
