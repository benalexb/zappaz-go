import {
  CancelledError,
  type InfiniteData,
  type Query,
  type QueryFilters,
} from '@tanstack/react-query'
import { atom } from 'jotai'
import { atomEffect } from 'jotai-effect'
import { queryClientAtom } from 'jotai-tanstack-query'
import { toast } from 'sonner'
import { z } from 'zod'
import { t } from '@/i18n'
import { ApiError } from '@/lib/api-error'
import { chatKeys, mergeEntities } from '@/lib/chat/merge'
import {
  chatEventSchema,
  contactSchema,
  conversationSchema,
  historySyncProgressSchema,
  type MessageDTO,
  mediaSchema,
  messageSchema,
  subscribeAckSchema,
} from '@/lib/chat/schemas'
import {
  originalEventSchema,
  transcriptEventSchema,
  translationSettingsEventSchema,
  translationUpdateEventSchema,
} from '@/lib/chat/translation'
import type { getChatMessages } from '@/services/chat'
import {
  applyChatConversationsAtom,
  applyChatMessagesAtom,
  chatAccessDeniedAtom,
  chatConnectionStatusAtom,
  chatDeletedConversationIdsAtom,
  chatLiveCacheAtom,
  chatOptimisticMessagesAtom,
  chatReconnectAttemptAtom,
  chatSessionStateAtom,
  chatSubscribedAtom,
  chatSubscribedSessionIdAtom,
  forgetChatConversationAtom,
  isBeforeLoadedMessages,
  isTemporaryReadError,
  selectedChatIsGroupAtom,
} from './chat-cache'
import { applyTranscriptsAtom, chatTranscriptsAtom } from './chat-transcripts'
import { applyTranslationsAtom, chatTranslationsAtom } from './chat-translation'
import { chatTypingAtom } from './chat-typing'
import { applyOriginalsAtom, chatOriginalsAtom } from './chat-writing'
import { appConnectionStatusAtom, appResyncSchema, appSocketAtom } from './realtime-app'
import {
  chatBulkLabelsOpenAtom,
  chatContactFormAtom,
  chatContactPanelAtom,
  chatContactQueryAtom,
  chatContactSearchAtom,
  chatConversationQueryAtom,
  chatConversationSearchAtom,
  chatConversationSelectionAtom,
  chatDeleteContactAtom,
  chatDeleteConversationIdsAtom,
  chatDraftsAtom,
  chatLabelFilterAtom,
  chatLabelManagerAtom,
  chatLabelTargetAtom,
  chatSessionIdAtom,
  clearChatSessionDraftsAtom,
  selectedChatIdAtom,
} from './ui'

type MessagePages = InfiniteData<Awaited<ReturnType<typeof getChatMessages>>>

const contactEvent = chatEventSchema(z.object({ contact: contactSchema }))
const typingEvent = chatEventSchema(z.object({ conversationId: z.uuid() }))
export const acknowledgeChatSyncErrorAtom = atom(
  null,
  async (get, _set, input: { sessionId: string; errorId: string }) => {
    const socket = get(appSocketAtom)
    try {
      if (!socket?.connected) throw new Error('Chat is disconnected')
      const result: unknown = await socket
        .timeout(10000)
        .emitWithAck('chat.sync.acknowledge', input)
      if (!z.object({ ok: z.literal(true) }).safeParse(result).success) {
        throw new Error('Acknowledgement rejected')
      }
    } catch {
      toast.error(t('chat:sync.dismissFailed'))
    }
  },
)
const conversationEvent = chatEventSchema(z.object({ conversation: conversationSchema }))
const conversationDeletedEvent = chatEventSchema(
  z.object({ conversationId: z.uuid(), deletedAt: z.iso.datetime() }),
)
const messageEvent = chatEventSchema(
  z.object({ message: messageSchema, source: z.enum(['live', 'history', 'send', 'update']) }),
)
const mediaEvent = chatEventSchema(z.object({ media: mediaSchema, message: messageSchema }))
const translationSettingsEvent = chatEventSchema(translationSettingsEventSchema)
const originalEvent = chatEventSchema(originalEventSchema)
const transcriptEvent = chatEventSchema(transcriptEventSchema)
const translationUpdateEvent = chatEventSchema(translationUpdateEventSchema)
const stateEvent = chatEventSchema(
  z.object({
    sessionId: z.uuid(),
    connected: z.boolean(),
    enabled: z.boolean(),
    syncStatus: z.enum(['idle', 'syncing', 'error']),
    syncProgress: historySyncProgressSchema.optional(),
  }),
)

const chatWhatsappConnectedAtom = atom((get) => get(chatSessionStateAtom)?.connected === true)

export const chatPresenceEffectAtom = atomEffect((get) => {
  const sessionId = get(chatSessionIdAtom)
  const conversationId = get(selectedChatIdAtom)
  const socket = get(appSocketAtom)
  const subscribed = get(chatSubscribedAtom)
  const subscribedSessionId = get(chatSubscribedSessionIdAtom)
  const status = get(chatConnectionStatusAtom)
  const connected = get(chatWhatsappConnectedAtom)
  if (
    !sessionId ||
    !conversationId ||
    !socket?.connected ||
    !subscribed ||
    subscribedSessionId !== sessionId ||
    status !== 'open' ||
    !connected ||
    // WhatsApp reports typing of one contact, not of a group.
    get(selectedChatIsGroupAtom) !== false
  )
    return
  let disposed = false
  socket
    .timeout(5000)
    .emit(
      'chat.presence.subscribe',
      { sessionId, conversationId },
      (error: Error | null, response: unknown) => {
        if (disposed) return
        if (error || !z.object({ ok: z.literal(true) }).safeParse(response).success)
          toast.error(t('chat:status.typingFailed'))
      },
    )
  return () => {
    disposed = true
  }
})

export const realtimeChatEffectAtom = atomEffect((get, set) => {
  const sessionId = get(chatSessionIdAtom)
  const socket = get(appSocketAtom)
  const queryClient = get(queryClientAtom)
  const reconnectAttemptNumber = get(chatReconnectAttemptAtom)
  if (!socket || !sessionId || get(chatAccessDeniedAtom)) return
  let disposed = false
  let authBlocked = false
  let subscriptionGeneration = 0
  let subscriptionRequest: Promise<boolean> | undefined
  let refreshing = false
  let refreshPending = false
  let stateRefreshPending = false
  // What the next pass of a reconciliation reloads: everything, or only what the last one missed.
  let reloadAll = false
  let missed = new Set<Query>()
  let staleOverlay = new Set<unknown>()
  const events = new Set<string>()
  const typingTimers = new Map<string, ReturnType<typeof setTimeout>>()
  let retryTimer: ReturnType<typeof setTimeout> | undefined
  let retrySubscription = false
  const retrySoon = () => {
    retryTimer ??= setTimeout(() => {
      const refreshState = retrySubscription
      retryTimer = undefined
      retrySubscription = false
      void reconcile(refreshState, false)
    }, 10000)
  }
  /**
   * Refetches and returns the queries whose request was cut off. Loading another page and
   * deleting a conversation do that, and the query then looks fresh but has the old pages.
   */
  const refetch = async (filters: QueryFilters) => {
    const done = queryClient.refetchQueries(filters, { cancelRefetch: false })
    const running = queryClient
      .getQueryCache()
      .findAll(filters)
      .filter((query) => query.state.fetchStatus !== 'idle')
    const results = Promise.allSettled(running.map((query) => query.promise))
    await done
    return (await results).flatMap((result, index) =>
      result.status === 'rejected' && result.reason instanceof CancelledError
        ? [running[index]]
        : [],
    )
  }
  // A burst of events asks for the same lists again and again. One request per second is
  // enough, and it does not use up the request limit that the rest of the page needs.
  const pendingRefetches = new Map<string, readonly unknown[]>()
  let refetchTimer: ReturnType<typeof setTimeout> | undefined
  const refetchSoon = (queryKey: readonly unknown[]) => {
    pendingRefetches.set(JSON.stringify(queryKey), queryKey)
    refetchTimer ??= setTimeout(() => {
      refetchTimer = undefined
      const queryKeys = [...pendingRefetches.values()]
      pendingRefetches.clear()
      for (const key of queryKeys) {
        // A running request can be older than the event, so ask again after it.
        if (queryClient.isFetching({ queryKey: key, type: 'active' })) refetchSoon(key)
        else {
          void queryClient.invalidateQueries({ queryKey: key, refetchType: 'none' })
          void refetch({ queryKey: key, type: 'active' }).then((cut) => {
            if (cut.length && !disposed && !authBlocked) refetchSoon(key)
          })
        }
      }
    }, 1000)
  }
  const stopTimers = () => {
    clearTimeout(retryTimer)
    clearTimeout(refetchTimer)
    retryTimer = undefined
    refetchTimer = undefined
    retrySubscription = false
    pendingRefetches.clear()
  }
  const clearTyping = (conversationId: string) => {
    if (!typingTimers.has(conversationId)) return
    clearTimeout(typingTimers.get(conversationId))
    typingTimers.delete(conversationId)
    set(chatTypingAtom, (current) => {
      const next = { ...current }
      delete next[`${sessionId}/${conversationId}`]
      return next
    })
  }
  const clearAllTyping = () => {
    for (const conversationId of typingTimers.keys()) clearTyping(conversationId)
  }
  set(chatConnectionStatusAtom, socket.connected ? 'connecting' : get.peek(appConnectionStatusAtom))
  const disposers: (() => void)[] = []
  const on: typeof socket.on = (event, listener) => {
    socket.on(event, listener)
    disposers.push(() => {
      socket.off(event, listener)
    })
    return socket
  }
  const loseAccess = (code: string) => {
    clearAllTyping()
    stopTimers()
    authBlocked = true
    set(chatAccessDeniedAtom, true)
    set(chatSubscribedAtom, false)
    set(chatSubscribedSessionIdAtom, null)
    set(chatConnectionStatusAtom, code === 'UNAUTHORIZED' ? 'unauthorized' : 'forbidden')
    set(chatLiveCacheAtom, { contacts: [], conversations: [], messages: [] })
    set(chatOptimisticMessagesAtom, [])
    set(chatTranslationsAtom, {})
    set(chatOriginalsAtom, {})
    set(chatTranscriptsAtom, {})
    if (code === 'UNAUTHORIZED') set(chatDraftsAtom, {})
    else set(clearChatSessionDraftsAtom, sessionId)
    set(chatContactFormAtom, null)
    set(chatContactPanelAtom, null)
    set(chatDeleteContactAtom, null)
    set(chatConversationSelectionAtom, null)
    set(chatDeleteConversationIdsAtom, [])
    set(chatContactSearchAtom, '')
    set(chatConversationSearchAtom, '')
    set(chatContactQueryAtom, '')
    set(chatConversationQueryAtom, '')
    set(chatLabelFilterAtom, null)
    set(chatLabelManagerAtom, null)
    set(chatLabelTargetAtom, null)
    set(chatBulkLabelsOpenAtom, false)
    void queryClient.cancelQueries({ queryKey: chatKeys.session(sessionId) })
    queryClient.removeQueries({ queryKey: chatKeys.session(sessionId) })
    if (socket.connected) socket.emit('chat.session.unsubscribe', { sessionId }, () => {})
  }
  const accept = (event: { eventId: string; sessionId: string }) => {
    if (disposed || authBlocked || event.sessionId !== sessionId || events.has(event.eventId))
      return false
    events.add(event.eventId)
    if (events.size > 1000) events.delete(events.values().next().value ?? '')
    return true
  }
  const subscribe = (): Promise<boolean> => {
    if (subscriptionRequest) return subscriptionRequest
    const generation = ++subscriptionGeneration
    const request = new Promise<boolean>((resolve) => {
      socket
        .timeout(5000)
        .emit('chat.session.subscribe', { sessionId }, (error: Error | null, raw: unknown) => {
          if (disposed || authBlocked || generation !== subscriptionGeneration)
            return resolve(false)
          const fail = () => {
            // A refused refresh leaves the subscription that the server already has.
            if (!get.peek(chatSubscribedAtom)) set(chatConnectionStatusAtom, 'error')
            retrySubscription = true
            retrySoon()
            resolve(false)
          }
          const result = subscribeAckSchema.safeParse(raw)
          if (error || !result.success) return fail()
          const ack = result.data
          if (!ack.ok) {
            if (ack.error.code !== 'UNAUTHORIZED' && ack.error.code !== 'FORBIDDEN') return fail()
            loseAccess(ack.error.code)
            return resolve(false)
          }
          if (ack.data.sessionId !== sessionId || !ack.data.subscribed) return fail()
          set(chatSubscribedAtom, true)
          set(chatSubscribedSessionIdAtom, sessionId)
          set(chatConnectionStatusAtom, 'open')
          resolve(true)
        })
    })
    subscriptionRequest = request
    void request.finally(() => {
      if (subscriptionRequest === request) subscriptionRequest = undefined
    })
    return request
  }
  const reconcile = async (refreshState = true, all = true) => {
    if (disposed || authBlocked || !socket.connected) return
    refreshPending = true
    stateRefreshPending ||= refreshState
    reloadAll ||= all
    if (refreshing) return
    refreshing = true
    try {
      do {
        refreshPending = false
        const refreshSessionState = stateRefreshPending
        stateRefreshPending = false
        if (refreshSessionState) await subscribe()
        const generation = subscriptionGeneration
        if (disposed || authBlocked || !socket.connected) return
        // Without a subscription nothing loads. With one, a refused refresh, for example over
        // the budget, must not prevent the HTTP recovery.
        if (!get.peek(chatSubscribedAtom)) return
        const everything = reloadAll
        reloadAll = false
        if (everything) {
          staleOverlay = new Set(Object.values(get.peek(chatLiveCacheAtom)).flat())
          await queryClient.invalidateQueries({
            queryKey: chatKeys.session(sessionId),
            refetchType: 'none',
          })
        }
        if (disposed || authBlocked || generation !== subscriptionGeneration) continue
        // Infinite queries refetch every loaded page, including late history/edits.
        const again = missed
        const filters: QueryFilters = {
          queryKey: chatKeys.session(sessionId),
          type: 'all',
          // These queries ask WhatsApp for the picture and the members; they are not snapshots.
          predicate: (query: Query) =>
            (everything || again.has(query)) &&
            !query.isDisabled() &&
            !query.isStatic() &&
            query.queryKey[2] !== 'avatar' &&
            query.queryKey[2] !== 'members',
        }
        // A request that already runs can be older than what this pass has to load. Right after
        // the first subscription it is not.
        const joined =
          refreshSessionState || !everything
            ? queryClient
                .getQueryCache()
                .findAll(filters)
                .filter((query) => query.state.fetchStatus !== 'idle')
            : []
        const cut = await refetch(filters)
        if (disposed || authBlocked || generation !== subscriptionGeneration) continue
        // A closed conversation that fails is loaded when it opens, so only what is on the
        // screen is worth another request.
        const failed = queryClient
          .getQueryCache()
          .findAll({ ...filters, type: 'active' })
          .filter(
            ({ queryKey, state }) =>
              ['conversations', 'conversation', 'messages'].includes(String(queryKey[2])) &&
              !!state.error &&
              isTemporaryReadError(state.error),
          )
        missed = new Set([...joined, ...cut, ...failed])
        if (joined.length || cut.length) refreshPending = true
        else if (failed.length) retrySoon()
        // Drop the overlay that the snapshot replaces, not drafts or pending sends, so that
        // absent/deleted entities cannot return. Until the snapshot is there, the overlay is
        // the only copy of what arrived live. Events that came meanwhile stay.
        else if (!reloadAll) {
          const replaced = staleOverlay
          set(chatLiveCacheAtom, (cache) => ({
            contacts: cache.contacts.filter((item) => !replaced.has(item)),
            conversations: cache.conversations.filter((item) => !replaced.has(item)),
            messages: cache.messages.filter((item) => !replaced.has(item)),
          }))
        }
        for (const query of queryClient
          .getQueryCache()
          .findAll({ queryKey: chatKeys.session(sessionId) })) {
          const [, , resource, conversationId] = query.queryKey
          if (
            (resource !== 'conversation' && resource !== 'messages') ||
            typeof conversationId !== 'string'
          )
            continue
          if (!(query.state.error instanceof ApiError) || query.state.error.status !== 404) continue
          // Deleted, or a group that the session ignores now and that can come back.
          set(chatLiveCacheAtom, (cache) => ({
            ...cache,
            conversations: cache.conversations.filter((item) => item.id !== conversationId),
            messages: cache.messages.filter((item) => item.conversationId !== conversationId),
          }))
          if (get.peek(selectedChatIdAtom) === conversationId) set(selectedChatIdAtom, null)
          queryClient.removeQueries({ queryKey: chatKeys.conversation(sessionId, conversationId) })
          queryClient.removeQueries({ queryKey: chatKeys.messages(sessionId, conversationId) })
        }
      } while (refreshPending && !disposed && !authBlocked && socket.connected)
    } finally {
      refreshing = false
    }
  }
  const connected = () => {
    reloadAll = true
    void subscribe().then((ok) => {
      if (ok) void reconcile(false)
    })
  }
  on('connect', connected)
  on('app.resync', (raw: unknown) => {
    if (appResyncSchema.safeParse(raw).success) void reconcile()
  })
  on('chat.typing', (raw: unknown) => {
    const result = typingEvent.safeParse(raw)
    if (!result.success || !accept(result.data) || !get.peek(chatSubscribedAtom)) return
    const { conversationId } = result.data.data
    if ((get.peek(chatDeletedConversationIdsAtom)[sessionId] ?? []).includes(conversationId)) return
    clearTimeout(typingTimers.get(conversationId))
    set(chatTypingAtom, (current) => ({ ...current, [`${sessionId}/${conversationId}`]: true }))
    typingTimers.set(
      conversationId,
      setTimeout(() => clearTyping(conversationId), 5000),
    )
  })
  on('chat.session.revoked', (raw: unknown) => {
    const parsed = z.object({ sessionId: z.string() }).safeParse(raw)
    if (parsed.success && parsed.data.sessionId === sessionId) loseAccess('FORBIDDEN')
  })
  on('chat.contact.upserted', (raw: unknown) => {
    const result = contactEvent.safeParse(raw)
    if (!result.success || !accept(result.data) || result.data.data.contact.sessionId !== sessionId)
      return
    const contact = result.data.data.contact
    const wasSaved = get
      .peek(chatLiveCacheAtom)
      .contacts.some((item) => item.id === contact.id && item.isSaved)
    set(chatLiveCacheAtom, (cache) => ({
      ...cache,
      contacts: mergeEntities(cache.contacts, [result.data.data.contact], sessionId),
    }))
    if (contact.isSaved || wasSaved) refetchSoon(chatKeys.contacts(sessionId).slice(0, 3))
  })
  on('chat.conversation.upserted', (raw: unknown) => {
    const result = conversationEvent.safeParse(raw)
    if (result.success && accept(result.data))
      set(applyChatConversationsAtom, [result.data.data.conversation])
  })
  on('chat.conversation.deleted', (raw: unknown) => {
    const result = conversationDeletedEvent.safeParse(raw)
    if (result.success && accept(result.data)) {
      clearTyping(result.data.data.conversationId)
      set(forgetChatConversationAtom, {
        sessionId,
        conversationId: result.data.data.conversationId,
      })
      refetchSoon([...chatKeys.session(sessionId), 'library'])
    }
  })
  const refetchMedia = ({ type, conversationId }: MessageDTO) => {
    refetchSoon([...chatKeys.session(sessionId), 'library'])
    const media = chatKeys.contactMedia(sessionId, conversationId)
    if (type === 'image' || type === 'video' || type === 'document') refetchSoon(media)
    else {
      refetchSoon([...media, 'summary'])
      refetchSoon([...media, 'library'])
    }
  }
  on('chat.message.upserted', (raw: unknown) => {
    const result = messageEvent.safeParse(raw)
    if (result.success && accept(result.data)) {
      const message = result.data.data.message
      if (message.sessionId === sessionId && !message.fromMe && result.data.data.source === 'live')
        clearTyping(message.conversationId)
      if (result.data.data.source === 'history') {
        // An import brings thousands. The first page shows the newest, and scrolling loads the rest.
        const queryKey = chatKeys.messages(sessionId, message.conversationId)
        const data = queryClient.getQueryData<MessagePages>(queryKey)
        if (!isBeforeLoadedMessages(message, data?.pages)) refetchSoon(queryKey)
      } else set(applyChatMessagesAtom, [message])
      refetchMedia(message)
    }
  })
  on('chat.media.updated', (raw: unknown) => {
    const result = mediaEvent.safeParse(raw)
    if (!result.success || !accept(result.data)) return
    const { media, message } = result.data.data
    if (
      media.sessionId !== sessionId ||
      media.conversationId !== message.conversationId ||
      media.messageRecordId !== message.id
    )
      return
    set(applyChatMessagesAtom, [message])
    refetchSoon([...chatKeys.session(sessionId), 'library'])
    refetchSoon(chatKeys.contactMedia(sessionId, message.conversationId))
  })
  on('chat.translation.settings', (raw: unknown) => {
    const result = translationSettingsEvent.safeParse(raw)
    if (!result.success || !accept(result.data)) return
    const { conversationId, settings } = result.data.data
    const queryKey = chatKeys.translation(sessionId, conversationId)
    // An answer that is under way can be older than this change.
    void queryClient
      .cancelQueries({ queryKey })
      .then(() => !disposed && !authBlocked && queryClient.setQueryData(queryKey, settings))
  })
  on('chat.translation.updated', (raw: unknown) => {
    const result = translationUpdateEvent.safeParse(raw)
    if (result.success && accept(result.data))
      set(applyTranslationsAtom, result.data.data.language, result.data.data.translations)
  })
  on('chat.translation.original', (raw: unknown) => {
    const result = originalEvent.safeParse(raw)
    if (result.success && accept(result.data)) set(applyOriginalsAtom, [result.data.data.original])
  })
  on('chat.translation.transcript', (raw: unknown) => {
    const result = transcriptEvent.safeParse(raw)
    if (result.success && accept(result.data))
      set(applyTranscriptsAtom, [result.data.data.transcript])
  })
  on('chat.session.state', (raw: unknown) => {
    const result = stateEvent.safeParse(raw)
    if (!result.success || !accept(result.data) || result.data.data.sessionId !== sessionId) return
    set(chatSessionStateAtom, result.data.data)
    if (!result.data.data.connected) clearAllTyping()
  })
  on('disconnect', () => {
    clearAllTyping()
    if (disposed || authBlocked) return
    stopTimers()
    subscriptionGeneration++
    subscriptionRequest = undefined
    set(chatSubscribedAtom, false)
    set(chatSubscribedSessionIdAtom, null)
    set(chatConnectionStatusAtom, 'closed')
  })
  on('connect_error', (error: Error & { data?: { code?: string } }) => {
    if (disposed || authBlocked) return
    const code = error.data?.code
    if (code === 'UNAUTHORIZED' || code === 'FORBIDDEN') loseAccess(code)
    else set(chatConnectionStatusAtom, 'error')
  })
  const reconnectAttempt = () => {
    if (!disposed && !authBlocked) set(chatConnectionStatusAtom, 'connecting')
  }
  socket.io.on('reconnect_attempt', reconnectAttempt)
  if (socket.connected) connected()
  else if (reconnectAttemptNumber > 0 && get.peek(appConnectionStatusAtom) !== 'unauthorized')
    socket.connect()
  return () => {
    disposed = true
    clearAllTyping()
    stopTimers()
    if (socket.connected) socket.emit('chat.session.unsubscribe', { sessionId }, () => {})
    for (const dispose of disposers) dispose()
    socket.io.off('reconnect_attempt', reconnectAttempt)
    events.clear()
    set(chatSubscribedAtom, false)
    set(chatSubscribedSessionIdAtom, null)
    if (!get(chatAccessDeniedAtom)) set(chatConnectionStatusAtom, 'idle')
    set(chatSessionStateAtom, null)
    set(chatLiveCacheAtom, { contacts: [], conversations: [], messages: [] })
    set(chatOptimisticMessagesAtom, [])
    set(chatTranslationsAtom, {})
    set(chatOriginalsAtom, {})
    set(chatTranscriptsAtom, {})
    set(chatContactFormAtom, null)
    set(chatContactPanelAtom, null)
    set(chatDeleteContactAtom, null)
    set(chatContactSearchAtom, '')
    set(chatConversationSearchAtom, '')
    set(chatContactQueryAtom, '')
    set(chatConversationQueryAtom, '')
    set(chatLabelFilterAtom, null)
    set(chatLabelManagerAtom, null)
    set(chatLabelTargetAtom, null)
    set(chatBulkLabelsOpenAtom, false)
    void queryClient.cancelQueries({ queryKey: chatKeys.session(sessionId) })
    queryClient.removeQueries({ queryKey: chatKeys.session(sessionId) })
  }
})
