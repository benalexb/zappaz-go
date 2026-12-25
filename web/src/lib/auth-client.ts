import { z } from 'zod'
import { t } from '@/i18n'
import type { User } from '../services/types'
import { ApiError } from './api-error'

type AuthError = { message?: string; status: number; code?: string }
type AuthResult<T> = { data: T | null; error: AuthError | null }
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
  let parsed: { message?: string; code?: string } | null = null
  if (text !== '') {
    try {
      parsed = JSON.parse(text)
    } catch {
      if (response.ok) return { data: null, error: { status: response.status } }
      return { data: null, error: { status: response.status } }
    }
  }
  if (response.ok) return { data: parsed as T, error: null }
  return {
    data: null,
    error: { status: response.status, message: parsed?.message, code: parsed?.code },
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

export function unwrapAuthResult<T>(result: {
  data: T | null
  error: { message?: string; status: number } | null
}): T {
  if (result.error)
    throw new ApiError(result.error.message ?? t('auth:failed'), result.error.status)
  if (!result.data) throw new ApiError(t('auth:sessionExpired'), 401)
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
