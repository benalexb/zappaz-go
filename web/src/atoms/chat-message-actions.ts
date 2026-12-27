import { atomWithMutation, queryClientAtom } from 'jotai-tanstack-query'
import { toast } from 'sonner'
import { t } from '@/i18n'
import { isRefused } from '@/lib/api-error'
import { chatKeys } from '@/lib/chat/merge'
import type { MessageDTO } from '@/lib/chat/schemas'
import { deleteChatMessage, editChatMessage } from '@/services/chat'

export const editChatMessageMutationAtom = atomWithMutation((get) => ({
  mutationKey: ['chat', 'edit-message'],
  retry: false,
  mutationFn: ({
    sessionId,
    conversationId,
    id,
    text,
    mentions,
  }: {
    sessionId: string
    conversationId: string
    id: string
    text: string
    mentions?: string[]
  }) => editChatMessage(sessionId, conversationId, id, { text, mentions }),
  onSuccess: (message: MessageDTO) => {
    void get(queryClientAtom).invalidateQueries({ queryKey: chatKeys.session(message.sessionId) })
  },
  onError: () => {
    toast.error(t('chat:edit.failed'))
  },
}))

export const deleteChatMessageMutationAtom = atomWithMutation((get) => ({
  mutationKey: ['chat', 'delete-message'],
  retry: false,
  mutationFn: ({
    sessionId,
    conversationId,
    id,
  }: {
    sessionId: string
    conversationId: string
    id: string
  }) => deleteChatMessage(sessionId, conversationId, id),
  onSuccess: (message: MessageDTO) => {
    void get(queryClientAtom).invalidateQueries({ queryKey: chatKeys.session(message.sessionId) })
  },
  onError: (error) => {
    toast.error(
      t(isRefused(error) ? 'chat:message.deleteFailed' : 'chat:message.deleteUnconfirmed'),
    )
  },
}))
