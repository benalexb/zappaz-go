import { authClient, unwrapAuthResult } from '@/lib/auth-client'

export async function getOAuthRequest(search: string, signal?: AbortSignal) {
  return unwrapAuthResult(await authClient.oauth.request({ search, fetchOptions: { signal } }))
}

export async function answerOAuthRequest(input: {
  query: string
  sessionId: string
  allow: boolean
}) {
  return unwrapAuthResult(await authClient.oauth.authorize(input))
}

export async function getOAuthConnections(signal?: AbortSignal) {
  return unwrapAuthResult(await authClient.oauth.list({ fetchOptions: { signal } })).connections
}

export async function deleteOAuthConnection(connectionId: string) {
  return unwrapAuthResult(await authClient.oauth.delete({ connectionId }))
}
