import { atom } from 'jotai'
import { atomWithMutation } from 'jotai-tanstack-query'
import { toast } from 'sonner'
import { t } from '@/i18n'
import { errorText } from '@/lib/error-text'
import { deleteChatConversation } from '@/services/chat'
import { forgetChatConversationAtom } from './chat-cache'
import { chatConversationSelectionAtom, chatSessionIdAtom } from './ui'

export const chatDeleteMutationAtom = atomWithMutation(() => ({
  mutationKey: ['chat', 'delete'],
  retry: false,
  mutationFn: async ({
    sessionId,
    conversationIds,
  }: {
    sessionId: string
    conversationIds: string[]
  }) => {
    const deleted: string[] = []
    const failed: { id: string; error: unknown }[] = []
    let pendingCleanup = false
    for (const id of new Set(conversationIds)) {
      try {
        const result = await deleteChatConversation(sessionId, id)
        deleted.push(id)
        if (result.mediaCleanup === 'pending') pendingCleanup = true
      } catch (error) {
        failed.push({ id, error })
      }
    }
    return { deleted, failed, pendingCleanup }
  },
}))
export const deleteChatConversationsAtom = atom(
  null,
  async (get, set, conversationIds: string[]): Promise<boolean> => {
    const sessionId = get(chatSessionIdAtom)
    if (!sessionId || !conversationIds.length || get(chatDeleteMutationAtom).isPending) return false
    try {
      const result = await get(chatDeleteMutationAtom).mutateAsync({ sessionId, conversationIds })
      for (const conversationId of result.deleted)
        set(forgetChatConversationAtom, { sessionId, conversationId })
      if (result.deleted.length) {
        if (result.pendingCleanup) toast.warning(t('chat:deleteConversation.cleanupPending'))
        else toast.success(t('chat:deleteConversation.done', { count: result.deleted.length }))
      }
      if (result.failed.length)
        toast.error(
          t('chat:deleteConversation.failedMany', {
            count: result.failed.length,
            reason: errorText(result.failed[0].error, t('chat:deleteConversation.failed')),
          }),
        )
      if (!result.failed.length && get(chatSessionIdAtom) === sessionId)
        set(chatConversationSelectionAtom, null)
      return result.failed.length === 0
    } catch (error) {
      toast.error(errorText(error, t('chat:deleteConversation.failedConnection')))
      return false
    }
  },
)
