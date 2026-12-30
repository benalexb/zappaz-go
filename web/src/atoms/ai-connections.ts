import type { Getter } from 'jotai'
import { atomWithMutation, atomWithQuery, queryClientAtom } from 'jotai-tanstack-query'
import { toast } from 'sonner'
import { t } from '@/i18n'
import { type AiConnection, type AiConnectionChanges, aiProviderName } from '@/lib/ai-connections'
import { errorText } from '@/lib/error-text'
import {
  createAiConnection,
  deleteAiConnection,
  getAiConnections,
  testAiConnection,
  updateAiConnection,
} from '@/services/ai-connections'

export const aiConnectionKeys = { all: ['account', 'ai-connections'] as const }

export const aiConnectionsAtom = atomWithQuery(() => ({
  queryKey: aiConnectionKeys.all,
  queryFn: ({ signal }) => getAiConnections(signal),
  retry: false,
}))

// The mutations wait for the new list, so the buttons stay off while the page shows the old one. They also load it after
// a failure: the connection may be gone.
const reload = (get: Getter) =>
  get(queryClientAtom).invalidateQueries({ queryKey: aiConnectionKeys.all })

// `gcTime: 0` and the `reset` in the dialog keep the key out of the mutation cache.
export const createAiConnectionAtom = atomWithMutation((get) => ({
  mutationFn: createAiConnection,
  gcTime: 0,
  onSuccess: () => toast.success(t('account:ai.added')),
  onError: (error: Error) => toast.error(errorText(error, t('account:ai.addFailed'))),
  onSettled: () => reload(get),
}))

export const updateAiConnectionAtom = atomWithMutation((get) => ({
  mutationFn: ({ id, changes }: { id: string; changes: AiConnectionChanges }) =>
    updateAiConnection(id, changes),
  gcTime: 0,
  onSuccess: () => toast.success(t('account:ai.saved')),
  onError: (error: Error) => toast.error(errorText(error, t('account:ai.saveFailed'))),
  onSettled: () => reload(get),
}))

export const deleteAiConnectionAtom = atomWithMutation((get) => ({
  mutationFn: deleteAiConnection,
  onSuccess: () => toast.success(t('account:ai.removed')),
  onError: (error: Error) => toast.error(errorText(error, t('account:ai.removeFailed'))),
  onSettled: () => reload(get),
}))

export const testAiConnectionAtom = atomWithMutation((get) => ({
  mutationFn: async (connection: AiConnection) => {
    await testAiConnection(connection.id)
    return connection
  },
  // The answer can come after the person left the page, so the text names the provider.
  onSuccess: (connection: AiConnection) => {
    toast.success(
      t('account:ai.testDone', { provider: aiProviderName(connection), model: connection.model }),
    )
  },
  onError: (error: Error) => {
    toast.error(errorText(error, t('account:ai.testFailed')))
    return reload(get)
  },
}))
