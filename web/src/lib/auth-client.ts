import { z } from 'zod'
import type { User } from '../services/types'
import { ApiError } from './api-error'

type AuthResult<T> = { data: T | null; error: ApiError | null }
type FetchOptions = { fetchOptions?: { signal?: AbortSignal } }
type Query = Record<string, string | number | undefined>

interface UserJSON {
  id: string
  email: string
  name: string
  lastName: string
  phone?: string | null
  role: 'USER' | 'ADMIN'
  createdAt: string
}

interface APIKey {
  id: string
  name: string | null
  start: string | null
  enabled: boolean
  expiresAt: string | null
  createdAt: string
  lastRequest: string | null
  metadata: { scope: 'global' } | { scope: 'session'; sessionId: string } | null
  permissions?: { global?: string[]; sessions?: string[] } | null
}

interface OAuthApp {
  name: string
  host: string
  company: string
}

interface OAuthSession {
  id: string
  displayName: string | null
  jid: string | null
  profilePictureUrl: string | null
}

/** What to ask the person, or where to go back to when the app's request is refused. */
export type OAuthRequest =
  | { redirectTo: string }
  | { redirectTo?: undefined; app: OAuthApp; user: UserJSON | null; sessions: OAuthSession[] }

export interface OAuthConnection {
  id: string
  app: OAuthApp
  sessionId: string
  displayName: string | null
  jid: string | null
  createdAt: string
  lastUsedAt: string
}

async function call<T>(
  method: 'GET' | 'POST',
  path: string,
  init: { body?: unknown; query?: Query; signal?: AbortSignal } = {},
): Promise<AuthResult<T>> {
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(init.query ?? {})) {
    if (value !== undefined) params.set(key, String(value))
  }
  const query = params.size > 0 ? `?${params.toString()}` : ''
  const response = await fetch(`/api/auth${path}${query}`, {
    method,
    credentials: 'same-origin',
    signal: init.signal,
    ...(init.body === undefined
      ? {}
      : { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(init.body) }),
  })
  const text = await response.text()
  let parsed: unknown = null
  let valid = true
  if (text !== '') {
    try {
      parsed = JSON.parse(text)
    } catch {
      valid = false
    }
  }
  if (response.ok && valid) return { data: parsed as T, error: null }
  return {
    data: null,
    error: new ApiError(`${path} answered ${response.status}`, response.status, parsed),
  }
}

export const authClient = {
  getSession: (o?: FetchOptions) =>
    call<{ session: unknown; user: UserJSON } | null>('GET', '/get-session', {
      signal: o?.fetchOptions?.signal,
    }),
  signIn: {
    email: (b: { email: string; password: string }) =>
      call<{ redirect: boolean; user: UserJSON }>('POST', '/sign-in/email', { body: b }),
  },
  signOut: () => call<{ success: boolean }>('POST', '/sign-out'),
  updateUser: (b: Record<string, unknown>) =>
    call<{ status: boolean }>('POST', '/update-user', { body: b }),
  changeEmail: (b: { newEmail: string }) =>
    call<{ status: boolean }>('POST', '/change-email', { body: b }),
  changePassword: (b: {
    currentPassword: string
    newPassword: string
    revokeOtherSessions?: boolean
  }) => call<{ user: UserJSON }>('POST', '/change-password', { body: b }),
  apiKey: {
    list: (o: { query?: Record<string, string>; fetchOptions?: { signal?: AbortSignal } }) =>
      call<{ apiKeys: APIKey[]; total: number }>('GET', '/api-key/list', {
        query: o.query,
        signal: o.fetchOptions?.signal,
      }),
    create: (b: unknown) => call<APIKey & { key: string }>('POST', '/api-key/create', { body: b }),
    delete: (b: { keyId: string }) =>
      call<{ success: boolean }>('POST', '/api-key/delete', { body: b }),
  },
  oauth: {
    request: (o: { search: string; fetchOptions?: { signal?: AbortSignal } }) =>
      call<OAuthRequest>('GET', `/oauth/request${o.search}`, { signal: o.fetchOptions?.signal }),
    authorize: (b: { query: string; sessionId: string; allow: boolean }) =>
      call<{ redirectTo: string }>('POST', '/oauth/authorize', { body: b }),
    list: (o?: FetchOptions) =>
      call<{ connections: OAuthConnection[] }>('GET', '/oauth/list', {
        signal: o?.fetchOptions?.signal,
      }),
    delete: (b: { connectionId: string }) =>
      call<{ success: boolean }>('POST', '/oauth/delete', { body: b }),
  },
  admin: {
    listUsers: (o: { query?: Query; fetchOptions?: { signal?: AbortSignal } }) =>
      call<{ users: UserJSON[]; total: number; limit?: number; offset?: number }>(
        'GET',
        '/admin/list-users',
        { query: o.query, signal: o.fetchOptions?.signal },
      ),
    createUser: (b: unknown) => call<{ user: UserJSON }>('POST', '/admin/create-user', { body: b }),
    updateUser: (b: unknown) => call<UserJSON>('POST', '/admin/update-user', { body: b }),
    setUserPassword: (b: { userId: string; newPassword: string }) =>
      call<{ status: boolean }>('POST', '/admin/set-user-password', { body: b }),
    setRole: (b: { userId: string; role: 'USER' | 'ADMIN' }) =>
      call<{ user: UserJSON }>('POST', '/admin/set-role', { body: b }),
    removeUser: (b: { userId: string }) =>
      call<{ success: boolean }>('POST', '/admin/remove-user', { body: b }),
  },
}

export function unwrapAuthResult<T>(result: { data: T | null; error: ApiError | null }): T {
  if (result.error) throw result.error
  if (!result.data) throw new ApiError('No session', 401, { code: 'UNAUTHORIZED' })
  return result.data
}

const userSchema = z.object({
  id: z.string(),
  email: z.email(),
  name: z.string(),
  lastName: z.string(),
  phone: z.string().nullish(),
  role: z.enum(['USER', 'ADMIN']),
  createdAt: z.coerce.date(),
})

export function toUser(input: unknown): User {
  const user = userSchema.parse(input)
  return {
    id: user.id,
    email: user.email,
    firstName: user.name,
    lastName: user.lastName,
    phone: user.phone ?? null,
    role: user.role,
    createdAt: user.createdAt.toISOString(),
  }
}
