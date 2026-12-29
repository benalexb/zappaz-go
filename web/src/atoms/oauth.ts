import { atomWithMutation, atomWithQuery, queryClientAtom } from 'jotai-tanstack-query'
import { toast } from 'sonner'
import { t } from '@/i18n'
import { isRefused } from '@/lib/api-error'
import { errorText } from '@/lib/error-text'
import {
  answerOAuthRequest,
  deleteOAuthConnection,
  getOAuthConnections,
  getOAuthRequest,
} from '@/services/oauth'

const oauthKeys = {
  request: ['oauth', 'request'] as const,
  connections: ['oauth', 'connections'] as const,
}

// The request is the address that the app opened. The page never changes it.
export const oauthRequestAtom = atomWithQuery(() => ({
  queryKey: oauthKeys.request,
  queryFn: ({ signal }) => getOAuthRequest(window.location.search, signal),
  retry: (count: number, error: Error) => !isRefused(error) && count < 2,
}))

export const answerOAuthRequestAtom = atomWithMutation((get) => ({
  mutationFn: (answer: { sessionId: string; allow: boolean }) =>
    answerOAuthRequest({ query: window.location.search.slice(1), ...answer }),
  // The page takes no place in the history: an answered request cannot be answered again.
  onSuccess: ({ redirectTo }: { redirectTo: string }) => window.location.replace(redirectTo),
  onError: (error: Error) => {
    toast.error(errorText(error, t('auth:oauth.failed')))
    // The login may have ended or the session may be gone, and then the page has to say so.
    void get(queryClientAtom).invalidateQueries({ queryKey: oauthKeys.request })
  },
}))

export const oauthConnectionsAtom = atomWithQuery(() => ({
  queryKey: oauthKeys.connections,
  queryFn: ({ signal }) => getOAuthConnections(signal),
  retry: false,
}))

export const deleteOAuthConnectionAtom = atomWithMutation((get) => ({
  mutationFn: deleteOAuthConnection,
  onSuccess: () => toast.success(t('apiKeys:connected.done')),
  onError: (error: Error) => toast.error(errorText(error, t('apiKeys:connected.failed'))),
  // After a failure too: the connection may already be gone.
  onSettled: () => void get(queryClientAtom).invalidateQueries({ queryKey: oauthKeys.connections }),
}))
