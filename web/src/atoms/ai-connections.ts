import { atom, type Getter } from 'jotai'
import { atomWithMutation, atomWithQuery, queryClientAtom } from 'jotai-tanstack-query'
import { toast } from 'sonner'
import { t } from '@/i18n'
import { type AiConnection, type AiConnectionChanges, aiProviderName } from '@/lib/ai-connections'
import { errorText } from '@/lib/error-text'
import {
  createAiConnection,
  deleteAiConnection,
  finishOpenRouter,
  getAiConnections,
  startOpenRouter,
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
const reload = async (get: Getter) => {
  const client = get(queryClientAtom)
  // The first load can still be running, with a list from before the change. A later one is replaced by the next line, and
  // a cancel would tell another change, which waits for it, that the list is there.
  if (!client.getQueryData(aiConnectionKeys.all))
    await client.cancelQueries({ queryKey: aiConnectionKeys.all })
  await client.invalidateQueries({ queryKey: aiConnectionKeys.all })
}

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

const leavingTime = 10_000
/** Leaves the page for OpenRouter, which sends the browser back to `/account/openrouter`. */
export const startOpenRouterAtom = atomWithMutation(() => ({
  mutationFn: startOpenRouter,
  // Pending while the browser leaves. The person can stop that, or go back to this page as it was.
  onSuccess: (url: string) => {
    window.location.assign(url)
    return new Promise<void>((resolve) => {
      setTimeout(resolve, leavingTime)
      window.addEventListener('pageshow', () => resolve(), { once: true })
    })
  },
  onError: (error: Error) => toast.error(errorText(error, t('account:ai.openRouterFailed'))),
}))

const finishingAtom = atom(false)
export const isFinishingOpenRouterAtom = atom((get) => get(finishingAtom))
/** Not a mutation, which would lose its state between the page that starts it and the account page. */
export const finishOpenRouterAtom = atom(
  null,
  async (get, set, input: Parameters<typeof finishOpenRouter>[0]) => {
    set(finishingAtom, true)
    try {
      await finishOpenRouter(input)
      toast.success(t('account:ai.openRouterAdded'))
    } catch (error) {
      toast.error(errorText(error, t('account:ai.openRouterFailed')))
    }
    await reload(get)
    set(finishingAtom, false)
  },
)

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
