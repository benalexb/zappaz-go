import { atomWithMutation, atomWithQuery, queryClientAtom } from 'jotai-tanstack-query'
import { toast } from 'sonner'
import { t } from '@/i18n'
import { errorText } from '@/lib/error-text'
import { createApiKey, getApiKeySessions, getApiKeys, revokeApiKey } from '@/services/api-keys'

export const apiKeyKeys = { all: ['account', 'api-keys'] as const }

export const apiKeySessionsAtom = atomWithQuery(() => ({
  queryKey: ['sessions', 'api-key-options'],
  queryFn: ({ signal }) => getApiKeySessions(signal),
}))

export const apiKeysAtom = atomWithQuery(() => ({
  queryKey: apiKeyKeys.all,
  queryFn: ({ signal }) => getApiKeys(signal),
  retry: false,
}))

export const createApiKeyAtom = atomWithMutation((get) => ({
  mutationFn: createApiKey,
  gcTime: 0,
  onSuccess: () => {
    void get(queryClientAtom).invalidateQueries({ queryKey: apiKeyKeys.all })
    toast.success(t('apiKeys:create.done'))
  },
  onError: (error: Error) => toast.error(errorText(error, t('apiKeys:create.failed'))),
}))

export const revokeApiKeyAtom = atomWithMutation((get) => ({
  mutationFn: revokeApiKey,
  onSuccess: () => {
    void get(queryClientAtom).invalidateQueries({ queryKey: apiKeyKeys.all })
    toast.success(t('apiKeys:revoke.done'))
  },
  onError: (error: Error) => toast.error(errorText(error, t('apiKeys:revoke.failed'))),
}))
