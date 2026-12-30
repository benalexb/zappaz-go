import { useAtom, useAtomValue, useSetAtom, useStore } from 'jotai'
import { queryClientAtom } from 'jotai-tanstack-query'
import { useCallback, useLayoutEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { userAtom } from '@/atoms/auth'
import {
  apiChatConversationsAtom,
  chatAccessEffectAtom,
  chatConnectionStatusAtom,
  chatConversationPagesAtom,
  chatKeys,
  chatMessagePagesAtom,
  chatSessionStateAtom,
  visibleChatConversationsAtom,
} from '@/atoms/chat-cache'
import { markApiChatReadAtom, sendApiChatTextAtom } from '@/atoms/chat-send'
import { chatOriginalsEffectAtom, chatTranscriptsEffectAtom } from '@/atoms/chat-stored'
import { chatTranslationEffectAtom } from '@/atoms/chat-translation'
import { lateOriginalsEffectAtom } from '@/atoms/chat-writing'
import { chatPresenceEffectAtom, realtimeChatEffectAtom } from '@/atoms/realtime-chat'
import { chatSessionIdAtom, claimChatDraftsAtom, selectedChatIdAtom } from '@/atoms/ui'
import ChatSearchSync from '@/components/chat/chat-search-sync'
import ChatStatusToasts from '@/components/chat/chat-status-toasts'
import ConversationList from '@/components/chat/conversation-list'
import ConversationPanel from '@/components/chat/conversation-panel'
import EditMessageDialog from '@/components/chat/messages/edit-message-dialog'
import { t as translate } from '@/i18n'
import { errorText } from '@/lib/error-text'
import { fetchOlderChatMessages } from '@/services/chat'

export default function ChatPage() {
  const { t } = useTranslation('chat')
  const store = useStore()
  const conversations = useAtomValue(apiChatConversationsAtom)
  const visibleConversations = useAtomValue(visibleChatConversationsAtom)
  const [selectedId, setSelectedId] = useAtom(selectedChatIdAtom)
  const sendApiMessage = useSetAtom(sendApiChatTextAtom)
  const markApiRead = useSetAtom(markApiChatReadAtom)
  const userId = useAtomValue(userAtom).data?.id
  const claimDrafts = useSetAtom(claimChatDraftsAtom)
  useLayoutEffect(() => {
    if (userId) claimDrafts(userId)
  }, [userId, claimDrafts])
  useAtomValue(realtimeChatEffectAtom)
  useAtomValue(chatPresenceEffectAtom)
  useAtomValue(chatAccessEffectAtom)
  useAtomValue(chatTranslationEffectAtom)
  useAtomValue(lateOriginalsEffectAtom)
  useAtomValue(chatOriginalsEffectAtom)
  useAtomValue(chatTranscriptsEffectAtom)
  const status = useAtomValue(chatConnectionStatusAtom)
  const sessionState = useAtomValue(chatSessionStateAtom)
  const conversationPages = useAtomValue(chatConversationPagesAtom)
  const messagePages = useAtomValue(chatMessagePagesAtom)
  const [announcement, setAnnouncement] = useState<'sent' | 'sentUnconfirmed' | null>(null)
  const listRef = useRef<HTMLDivElement>(null)
  const selectedConversation = conversations.find((conversation) => conversation.id === selectedId)
  const onRead = useCallback(
    (messageId: string) => {
      if (!selectedId) return
      void markApiRead({ conversationId: selectedId, messageId }).catch((error) =>
        toast.error(errorText(error, translate('chat:read.markFailed'))),
      )
    },
    [selectedId, markApiRead],
  )

  return (
    <div className="flex h-full min-h-0 flex-col bg-background">
      <h1 className="sr-only">{t('title')}</h1>
      <ChatStatusToasts />
      <ChatSearchSync />
      <EditMessageDialog conversation={selectedConversation} />
      <div ref={listRef} className="flex min-h-0 flex-1 overflow-hidden">
        <ConversationList
          conversations={visibleConversations}
          selectedId={selectedId}
          hasMore={conversationPages.hasNextPage}
          loadingMore={conversationPages.isFetchingNextPage}
          loading={conversationPages.isPending && conversationPages.isEnabled}
          onLoadMore={() => {
            void conversationPages.fetchNextPage()
          }}
          onSelect={(id) => {
            setSelectedId(id)
            setAnnouncement(null)
          }}
        />
        <ConversationPanel
          conversation={selectedConversation}
          sendDisabled={status !== 'open' || !sessionState?.connected || !sessionState.enabled}
          loading={messagePages.isPending}
          hasOlder={messagePages.hasNextPage}
          loadingOlder={messagePages.isFetchingNextPage}
          onLoadOlder={() => messagePages.fetchNextPage()}
          onAskPhone={async () => {
            if (!selectedConversation) return true
            const { sessionId, id } = selectedConversation
            const { imported, hasMore } = await fetchOlderChatMessages(sessionId, id)
            if (!imported) return hasMore
            // The user can leave the conversation during the wait. The query then belongs to another one.
            const shown = () =>
              store.get(selectedChatIdAtom) === id && store.get(chatSessionIdAtom) === sessionId
            if (!shown()) {
              await store
                .get(queryClientAtom)
                .invalidateQueries({ queryKey: chatKeys.messages(sessionId, id) })
              return hasMore
            }
            // The new messages can fill up the last page or come after it.
            const { data } = await messagePages.refetch()
            if (shown() && data?.pages.at(-1)?.page.hasMore) await messagePages.fetchNextPage()
            return hasMore
          }}
          onRead={onRead}
          onBack={() => {
            const selectedButton = listRef.current?.querySelector<HTMLButtonElement>(
              'button[aria-current="true"]',
            )
            setSelectedId(null)
            requestAnimationFrame(() => selectedButton?.focus())
          }}
          onSend={async (text, file, voice, mentions, original) => {
            if (!selectedId) return false
            setAnnouncement(null)
            const sent = await sendApiMessage({
              conversationId: selectedId,
              text,
              file,
              voice,
              mentions,
              original,
            })
            setAnnouncement(sent ? 'sent' : 'sentUnconfirmed')
            return sent
          }}
        />
      </div>
      <p role="status" className="sr-only top-0 left-0">
        {announcement && t(announcement)}
      </p>
    </div>
  )
}
