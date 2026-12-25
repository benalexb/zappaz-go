import { afterEach, expect, test } from 'bun:test'
import type { AxiosAdapter } from 'axios'
import { AxiosError } from 'axios'
import { activateLocale } from '../../src/i18n'
import { api, request } from '../../src/lib/api-client'
import { ApiError } from '../../src/lib/api-error'
import { authClient } from '../../src/lib/auth-client'
import { errorText } from '../../src/lib/error-text'
import en from '../../src/locales/en'
import es from '../../src/locales/es'
import ptBR from '../../src/locales/pt-BR'

const { adapter } = api.defaults
const originalFetch = globalThis.fetch

afterEach(() => {
  api.defaults.adapter = adapter
  globalThis.fetch = originalFetch
  activateLocale('pt-BR', ptBR)
})

// The catalogs have the same keys, which catalogs.test.ts checks, so one of them is enough here.
test('every code that the server declares has a translation, and no other code has one', async () => {
  const source = await Bun.file('../internal/apperr/apperr.go').text()
  const declared = [...source.matchAll(/^\s*Code\w*\s+(?:Code\s*)?=\s*"([^"]+)"/gm)].map((match) => match[1])
  expect(declared).toContain('LAST_ADMIN')
  expect(Object.keys(en.catalog.errors.codes).sort()).toEqual(declared.sort())
})

/** The error of a request that the server answered like this. */
const failedRequest = async (status: number, data: unknown) => {
  api.defaults.adapter = (async (config) => {
    throw new AxiosError('Request failed', undefined, config, null, { config, status, data, statusText: '', headers: {} })
  }) satisfies AxiosAdapter
  return request('/anything').then(() => { throw new Error('the request did not fail') }, (error: unknown) => error)
}
const fallback = 'No se pudo guardar.'

test('a failed action shows Spanish, whatever the server wrote', async () => {
  activateLocale('es', es)

  globalThis.fetch = (async () => Response.json({ message: 'Invalid email or password', code: 'INVALID_EMAIL_OR_PASSWORD' }, { status: 401 })) as unknown as typeof fetch
  const { error } = await authClient.signIn.email({ email: 'a@example.com', password: 'x' })
  expect(errorText(error, fallback)).toBe('Correo electrónico o contraseña incorrectos.')

  const body = (code: string) => ({ error: { code, message: 'English for developers' } })
  expect(errorText(await failedRequest(404, body('CONVERSATION_NOT_FOUND')), fallback)).toBe('No se encontró esta conversación.')
  expect(errorText(await failedRequest(409, body('CONTACT_PHONE_TAKEN')), fallback)).toBe('Este teléfono ya está guardado en los contactos de esta sesión.')
  expect(errorText(await failedRequest(418, body('A_NEWER_SERVER')), fallback)).toBe(fallback)
  // A path inside the catalog, and a name that every object has.
  for (const code of ['', 'toString', 'NOT_FOUND.x'])
    expect(errorText(await failedRequest(400, body(code)), fallback)).toBe(fallback)
})

test('a failure without a code shows the text of the action', async () => {
  activateLocale('es', es)
  for (const data of [undefined, '', '<html>Bad gateway</html>', { error: 'Bad gateway' }, { error: { code: 7 } }])
    expect(errorText(await failedRequest(502, data), fallback)).toBe(fallback)
  for (const error of [new Error('Network Error'), 'text', null, undefined]) expect(errorText(error, fallback)).toBe(fallback)
})

test('an error keeps the code, the English message and the rejected fields', () => {
  const issues = [{ path: 'config.signatureName', message: 'Too long', code: 'too_big' }]
  const error = new ApiError('Request failed', 400, { error: { code: 'VALIDATION_ERROR', message: 'Invalid request', issues } })
  expect(error).toMatchObject({ status: 400, code: 'VALIDATION_ERROR', message: 'Invalid request' })
  expect(error.issues.map((issue) => issue.path)).toEqual(['config.signatureName'])
  expect(new ApiError('Request failed', 0)).toMatchObject({ status: 0, code: undefined, message: 'Request failed', issues: [] })
})
