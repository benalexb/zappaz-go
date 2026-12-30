import { useAtomValue, useSetAtom } from 'jotai'
import { Fragment, useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { chatEarlierTranslationAtom, translateEarlierAtom } from '@/atoms/chat-translation'
import { Button } from '@/components/ui/button'
import { useFormat } from '@/hooks/use-format'
import { t as translate } from '@/i18n'
import { groupChatMessages } from '@/lib/chat/group-messages'
import type { ReplyDTO } from '@/lib/chat/schemas'
import { type ChatMessage, messageDay } from '@/lib/chat/types'
import { errorText } from '@/lib/error-text'
import { cn } from '@/lib/utils'
import MediaGallery from './media-gallery'
import MessageBubble from './message-bubble'
import TypingBubble from './typing-bubble'
import { usePersonName } from './use-participant-name'

interface MessageHistoryProps {
  conversationId: string
  displayName: string
  /** A group shows who sent each message. */
  group?: boolean
  messages: ChatMessage[]
  typing?: boolean
  avatarUrl?: string | null
  loading?: boolean
  hasOlder?: boolean
  loadingOlder?: boolean
  onLoadOlder?: () => Promise<unknown>
  /** Imports messages that are only on the phone. False when the phone has no more. */
  onAskPhone?: () => Promise<boolean>
  scrollToBottomRequest?: number
}

const isNearBottom = (history: HTMLElement) =>
  history.scrollHeight - history.scrollTop - history.clientHeight < 80

/** The distance of a message from the start of the scrolled content. */
const messageTop = (history: HTMLElement, id: string) => {
  const item = Array.from(history.querySelectorAll<HTMLElement>('[data-message-id]')).find(
    ({ dataset }) => dataset.messageId === id,
  )
  return item
    ? item.getBoundingClientRect().top - history.getBoundingClientRect().top + history.scrollTop
    : null
}

/** How far a message is below the upper edge of what is visible. */
const offsetOf = (history: HTMLElement, element: HTMLElement) =>
  element.getBoundingClientRect().top - history.getBoundingClientRect().top

/** The first message that begins in the visible part, so that a message above it can grow. */
const messageInView = (history: HTMLElement) => {
  const items = history.querySelectorAll<HTMLElement>('[data-message-id]')
  let low = 0
  let high = items.length - 1
  while (low < high) {
    const middle = (low + high) >> 1
    if (offsetOf(history, items[middle]) < 0) low = middle + 1
    else high = middle
  }
  // A tall message can fill everything that is visible.
  if (low > 0 && offsetOf(history, items[low]) >= history.clientHeight) low--
  const element = items[low]
  return element ? { element, offset: offsetOf(history, element) } : null
}

export default function MessageHistory({
  conversationId,
  displayName,
  group: isGroup = false,
  messages,
  typing = false,
  avatarUrl,
  loading,
  hasOlder,
  loadingOlder,
  onLoadOlder,
  onAskPhone,
  scrollToBottomRequest,
}: MessageHistoryProps) {
  const { t } = useTranslation('chat')
  const format = useFormat()
  const personName = usePersonName()
  const senderName = ({ fromMe, sender }: ChatMessage) =>
    isGroup && !fromMe ? (personName(sender.jid, sender.name) ?? t('contactFallback')) : null
  const earlierTranslationId = useAtomValue(chatEarlierTranslationAtom)
  const translateEarlier = useSetAtom(translateEarlierAtom)
  const historyRef = useRef<HTMLDivElement>(null)
  const contentRef = useRef<HTMLDivElement>(null)
  const anchor = useRef<{ height: number; top: number } | null>(null)
  const nearBottom = useRef(true)
  const lastScrollTop = useRef(0)
  const reading = useRef<ReturnType<typeof messageInView>>(null)
  const [mediaSelection, setMediaSelection] = useState<{
    messageId: string
    sessionId: string
    conversationId: string
    blob: Blob | null
  } | null>(null)
  const mediaTrigger = useRef<HTMLElement | null>(null)
  const [phone, setPhone] = useState<'ready' | 'loading' | 'end'>('ready')
  const first = useRef<{ id: string; top: number; lastId?: string } | null>(null)
  const [highlightedId, setHighlightedId] = useState<string | null>(null)
  const highlightTimer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const navigation = useRef(0)
  const latest = useRef({ messages, hasOlder, loadingOlder, onLoadOlder })
  useLayoutEffect(() => {
    latest.current = { messages, hasOlder, loadingOlder, onLoadOlder }
  }, [messages, hasOlder, loadingOlder, onLoadOlder])
  const firstId = messages[0]?.id
  const lastId = messages.at(-1)?.id
  const groups = groupChatMessages(messages.filter((message) => message.type !== 'album'))
  // A message that is being sent has the ID '', and so has a quote whose ID the server could not store.
  const messagesByWaId = new Map(
    messages
      .filter((message) => message.messageId)
      .map((message) => [
        `${message.sessionId}/${message.conversationId}/${message.messageId}`,
        message,
      ]),
  )
  const scrollToBottom = useCallback(() => {
    const history = historyRef.current
    if (!history?.clientHeight) return
    history.scrollTop = history.scrollHeight
    lastScrollTop.current = history.scrollTop
  }, [])
  /** Puts the message that the person reads back in its place after something above it has changed its height. */
  const keepReading = useCallback((history: HTMLElement) => {
    // Hidden behind the contact details or an attachment, nothing has a place.
    if (!history.clientHeight) return
    const { element, offset = 0 } = reading.current ?? {}
    if (element?.isConnected) {
      history.scrollTop += offsetOf(history, element) - offset
      lastScrollTop.current = history.scrollTop
    }
    // The end can come to the person, when the history gets higher or a message at the end shorter.
    nearBottom.current = history.scrollHeight - history.scrollTop - history.clientHeight <= 1
    reading.current = nearBottom.current ? null : messageInView(history)
  }, [])
  // biome-ignore lint/correctness/useExhaustiveDependencies: Changing conversations cancels pending reply navigation and highlighting.
  useEffect(
    () => () => {
      navigation.current++
      if (highlightTimer.current) clearTimeout(highlightTimer.current)
    },
    [conversationId],
  )

  const navigateToReply = useCallback(
    async (reply: ReplyDTO) => {
      if (!reply.messageRecordId && !reply.messageId) {
        toast.info(translate('chat:quote.unavailable'))
        return
      }
      const request = ++navigation.current
      const active = () => navigation.current === request
      const findMessage = () =>
        latest.current.messages.find(
          (message) =>
            message.conversationId === conversationId &&
            (reply.messageRecordId
              ? message.id === reply.messageRecordId || message.messageId === reply.messageId
              : message.messageId === reply.messageId),
        )
      nearBottom.current = false
      while (active()) {
        const target = findMessage()
        if (target) {
          if (target.deletedAt) {
            toast.info(translate('chat:quote.deleted'))
            return
          }
          const history = historyRef.current
          const element = Array.from(
            history?.querySelectorAll<HTMLElement>('[data-message-id]') ?? [],
          ).find((item) => item.dataset.messageId === target.id)
          if (!history || !element) return
          anchor.current = null
          history.scrollTop +=
            element.getBoundingClientRect().top -
            history.getBoundingClientRect().top -
            (history.clientHeight - element.offsetHeight) / 2
          lastScrollTop.current = history.scrollTop
          nearBottom.current = false
          reading.current = messageInView(history)
          if (highlightTimer.current) clearTimeout(highlightTimer.current)
          setHighlightedId(target.id)
          highlightTimer.current = setTimeout(() => setHighlightedId(null), 1000)
          return
        }
        const { hasOlder: more, loadingOlder: busy, onLoadOlder: load } = latest.current
        if (!more || !load) {
          toast.info(translate('chat:quote.unavailable'))
          return
        }
        const first = latest.current.messages[0]?.id
        const history = historyRef.current
        if (!history) return
        if (!busy) {
          anchor.current = { height: history.scrollHeight, top: history.scrollTop }
          try {
            const result = await load()
            if (result && typeof result === 'object' && 'isError' in result && result.isError)
              throw new Error('Failed to load messages')
          } catch {
            if (active()) {
              anchor.current = null
              toast.error(translate('chat:quote.loadFailed'))
            }
            return
          }
        }
        // Wait for the query cache to render the fetched page before looking for the target.
        let attempts = 0
        while (
          active() &&
          latest.current.messages[0]?.id === first &&
          latest.current.hasOlder &&
          attempts++ < 100
        ) {
          await new Promise((resolve) => setTimeout(resolve, 20))
        }
        if (active() && attempts >= 100) {
          anchor.current = null
          toast.error(translate('chat:quote.loadFailed'))
          return
        }
      }
    },
    [conversationId],
  )
  // biome-ignore lint/correctness/useExhaustiveDependencies: Conversation and initial loading transitions must reset the scroll position.
  useLayoutEffect(() => {
    nearBottom.current = true
    anchor.current = null
    scrollToBottom()
  }, [conversationId, loading, scrollToBottom])
  useLayoutEffect(() => {
    if (!scrollToBottomRequest) return
    // Sending explicitly returns to the latest message, even during older-page loading.
    nearBottom.current = true
    anchor.current = null
    scrollToBottom()
  }, [scrollToBottomRequest, scrollToBottom])
  useLayoutEffect(() => {
    const history = historyRef.current
    const content = contentRef.current
    if (!history || !content) return
    // Media and translations can resize the history after its first render, without new messages.
    const observer = new ResizeObserver(() => {
      if (anchor.current) return
      if (nearBottom.current) scrollToBottom()
      else keepReading(history)
    })
    observer.observe(content)
    observer.observe(history)
    return () => observer.disconnect()
  }, [scrollToBottom, keepReading])
  // biome-ignore lint/correctness/useExhaustiveDependencies: Page boundaries trigger scroll restoration after message rendering.
  useLayoutEffect(() => {
    const history = historyRef.current
    if (!history) return
    if (anchor.current) {
      if (loadingOlder) return
      history.scrollTop = anchor.current.top + history.scrollHeight - anchor.current.height
      lastScrollTop.current = history.scrollTop
      anchor.current = null
      reading.current = messageInView(history)
    } else if (
      first.current &&
      first.current.id !== firstId &&
      (!nearBottom.current || first.current.lastId === lastId)
    ) {
      // Messages from the phone come at any time, so the messages that were there keep their place.
      const top = messageTop(history, first.current.id)
      if (top !== null) history.scrollTop += top - first.current.top
      lastScrollTop.current = history.scrollTop
      nearBottom.current = isNearBottom(history)
      reading.current = messageInView(history)
    } else if (nearBottom.current) scrollToBottom()
    const top = firstId ? messageTop(history, firstId) : null
    first.current = firstId && top !== null ? { id: firstId, top, lastId } : null
  }, [firstId, lastId, loadingOlder, loading, scrollToBottom])

  return (
    <section
      ref={historyRef}
      tabIndex={-1}
      aria-label={t('conversation.history', { name: displayName })}
      onScroll={(event) => {
        const element = event.currentTarget
        if (!element.clientHeight) return
        // A queued automatic scroll can arrive after an image has increased scrollHeight.
        // Only a changed scroll position can detach the history from the bottom.
        if (element.scrollTop === lastScrollTop.current) return
        lastScrollTop.current = element.scrollTop
        nearBottom.current = element.scrollHeight - element.scrollTop - element.clientHeight < 80
        reading.current = nearBottom.current ? null : messageInView(element)
      }}
      className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 pt-5 pb-4 outline-none [overflow-anchor:none] md:px-6"
    >
      <div ref={contentRef}>
        {hasOlder && (
          <div className="mb-4 text-center">
            <Button
              variant="outline"
              size="sm"
              disabled={loadingOlder}
              onClick={() => {
                const history = historyRef.current
                if (!history || !onLoadOlder) return
                anchor.current = { height: history.scrollHeight, top: history.scrollTop }
                nearBottom.current = false
                void onLoadOlder()
              }}
            >
              {loadingOlder ? t('loading') : t('conversation.loadOlder')}
            </Button>
          </div>
        )}
        {!hasOlder && !loading && messages.length > 0 && (onAskPhone || phone !== 'ready') && (
          <div className="mb-4 text-center">
            <p
              role="status"
              className={phone === 'end' ? 'text-sm text-muted-foreground' : 'sr-only'}
            >
              {phone === 'end' && t('conversation.phoneEnd')}
              {phone === 'loading' && t('conversation.phoneLoading')}
            </p>
            {phone !== 'end' && (
              <Button
                variant="outline"
                size="sm"
                disabled={!onAskPhone}
                aria-disabled={phone === 'loading'}
                className="aria-disabled:opacity-50"
                onClick={async () => {
                  if (!onAskPhone || phone === 'loading') return
                  setPhone('loading')
                  try {
                    setPhone((await onAskPhone()) ? 'ready' : 'end')
                  } catch (error) {
                    setPhone('ready')
                    toast.error(errorText(error, translate('chat:conversation.phoneFailed')))
                  }
                }}
              >
                {phone === 'loading'
                  ? t('conversation.phoneLoading')
                  : t('conversation.phoneOlder')}
              </Button>
            )}
          </div>
        )}
        {loading && (
          <p role="status" className="py-4 text-center text-sm text-muted-foreground">
            {t('conversation.historyLoading')}
          </p>
        )}
        {groups.length ? (
          <ol className="flex flex-col gap-3">
            {groups.map((group, index) => {
              const message = group[0]
              const previous = groups[index - 1]?.at(-1)
              // The name stands above the first of the messages that a person sends in a row.
              const showSender =
                previous?.sender.jid !== message.sender.jid ||
                previous.fromMe !== message.fromMe ||
                senderName(previous) !== senderName(message) ||
                messageDay(previous) !== messageDay(message)
              const renderMessage = (item: ChatMessage, grouped = false) => {
                const name = senderName(item)
                const quoted = item.replyTo
                  ? messagesByWaId.get(
                      `${item.sessionId}/${item.conversationId}/${item.replyTo.messageId}`,
                    )
                  : undefined
                // In a private chat, the server says when it does not know who wrote the quoted message.
                const quotedContact =
                  (quoted ?? item.replyTo)?.fromMe === false
                    ? (quoted?.sender.name ?? displayName)
                    : undefined
                return (
                  <MessageBubble
                    key={item.id}
                    message={item}
                    quotedMessage={quoted}
                    contactName={
                      isGroup
                        ? (personName(
                            quoted?.sender.jid ?? item.replyTo?.senderJid ?? null,
                            quoted?.sender.name,
                          ) ?? undefined)
                        : quotedContact
                    }
                    sender={name ? { name, visible: showSender && !grouped } : undefined}
                    grouped={grouped}
                    highlighted={highlightedId === item.id}
                    onNavigateReply={(reply) => {
                      void navigateToReply(reply)
                    }}
                    onOpenMedia={(messageId, blob) => {
                      mediaTrigger.current =
                        document.activeElement instanceof HTMLElement
                          ? document.activeElement
                          : null
                      setMediaSelection({
                        messageId,
                        sessionId: item.sessionId,
                        conversationId: item.conversationId,
                        blob,
                      })
                    }}
                    audioSender={{
                      name: item.fromMe ? t('you') : (name ?? item.sender.name ?? displayName),
                      avatarUrl: item.fromMe || isGroup ? null : (avatarUrl ?? null),
                    }}
                  />
                )
              }
              const groupSender = showSender ? senderName(message) : null
              return (
                <Fragment key={message.id}>
                  {group.some((item) => item.id === earlierTranslationId) && (
                    <li className="text-center">
                      <Button
                        variant="outline"
                        size="sm"
                        onClick={() => {
                          // The button moves or goes away, and the focus must not go with it.
                          historyRef.current?.focus({ preventScroll: true })
                          translateEarlier()
                        }}
                      >
                        {t('translation.earlier')}
                      </Button>
                    </li>
                  )}
                  {(!previous || messageDay(previous) !== messageDay(message)) && (
                    <li className="my-2 text-center">
                      <span className="inline-block rounded-md border bg-card px-3 py-1 text-xs text-muted-foreground">
                        {format.date(message.orderAt, {
                          day: 'numeric',
                          month: 'long',
                          year: 'numeric',
                        })}
                      </span>
                    </li>
                  )}
                  {group.length > 1 ? (
                    <li
                      data-slot="message-media-group"
                      className={cn('flex flex-col', message.fromMe ? 'items-end' : 'items-start')}
                    >
                      {groupSender && (
                        <p
                          aria-hidden="true"
                          className="mb-1 max-w-full truncate px-1 text-xs font-semibold text-primary"
                        >
                          {groupSender}
                        </p>
                      )}
                      <ol
                        aria-label={t('conversation.imageGroup', { count: group.length })}
                        className="grid w-full max-w-[min(88%,28rem)] grid-cols-2 items-start gap-1 md:max-w-[min(85%,28rem)]"
                      >
                        {group.map((item) => renderMessage(item, true))}
                      </ol>
                    </li>
                  ) : (
                    renderMessage(message)
                  )}
                </Fragment>
              )
            })}
          </ol>
        ) : (
          !loading &&
          !typing && (
            <p className="py-12 text-center text-sm text-muted-foreground">
              {t('conversation.noMessages')}
            </p>
          )
        )}
        {typing && <TypingBubble displayName={displayName} />}
      </div>
      {mediaSelection && (
        <MediaGallery
          key={`${mediaSelection.sessionId}/${mediaSelection.conversationId}/${mediaSelection.messageId}`}
          messages={messages}
          sessionId={mediaSelection.sessionId}
          conversationId={mediaSelection.conversationId}
          displayName={displayName}
          avatarUrl={avatarUrl}
          initialMessageId={mediaSelection.messageId}
          initialBlob={mediaSelection.blob}
          onClose={() => setMediaSelection(null)}
          onRestoreFocus={() => {
            if (mediaTrigger.current?.isConnected)
              mediaTrigger.current.focus({ preventScroll: true })
            else historyRef.current?.focus({ preventScroll: true })
          }}
        />
      )}
    </section>
  )
}
