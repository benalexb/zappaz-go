import { atom } from 'jotai'
import { atomWithQuery } from 'jotai-tanstack-query'
import { chatParticipants } from '@/lib/chat/mentions'
import { chatKeys } from '@/lib/chat/merge'
import { getChatMembers } from '@/services/chat'
import {
  chatReadsEnabledAtom,
  chatSessionStateAtom,
  retryRead,
  retryReadDelay,
  selectedChatAtom,
  selectedChatIsGroupAtom,
} from './chat-cache'
import { chatSessionIdAtom, selectedChatIdAtom } from './ui'

const connectedAtom = atom((get) => {
  const state = get(chatSessionStateAtom)
  return !!state?.connected && state.enabled
})

/** The members of the open group. */
export const chatMembersAtom = atomWithQuery((get) => {
  const sessionId = get(chatSessionIdAtom) ?? ''
  const conversationId = get(selectedChatIdAtom) ?? ''
  return {
    queryKey: chatKeys.members(sessionId, conversationId),
    enabled: get(chatReadsEnabledAtom) && get(connectedAtom) && !!get(selectedChatIsGroupAtom),
    // Each request asks WhatsApp, and each send invalidates the session. The mention menu
    // refreshes an old list.
    staleTime: 'static' as const,
    retry: retryRead,
    retryDelay: retryReadDelay,
    // Without the signal, the change that enables the query does not cancel and repeat the request.
    queryFn: () => getChatMembers(sessionId, conversationId),
  }
})

export const chatParticipantsAtom = atom((get) =>
  chatParticipants(get(chatMembersAtom).data ?? [], get(selectedChatAtom)?.messages ?? []),
)
