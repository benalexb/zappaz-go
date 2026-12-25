import { authClient, unwrapAuthResult } from '@/lib/auth-client'
import { getAllSessions } from './session'

export async function getApiKeys(signal?: AbortSignal) {
  return unwrapAuthResult(
    await authClient.apiKey.list({
      query: { sortBy: 'createdAt', sortDirection: 'desc' },
      fetchOptions: { signal },
    }),
  )
}

export async function createApiKey(input: {
  name: string
  expiresIn?: number | null
  metadata: { scope: 'global' } | { scope: 'session'; sessionId: string }
}) {
  return unwrapAuthResult(await authClient.apiKey.create(input))
}

export async function getApiKeySessions(signal?: AbortSignal) {
  return [...(await getAllSessions(false, signal)), ...(await getAllSessions(true, signal))]
}

export async function revokeApiKey(keyId: string) {
  return unwrapAuthResult(await authClient.apiKey.delete({ keyId }))
}
