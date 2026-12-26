import { afterEach, expect, test } from 'bun:test'
import { QueryClient } from '@tanstack/react-query'
import { createStore } from 'jotai/vanilla'
import { queryClientAtom } from 'jotai-tanstack-query'
import { z } from 'zod'
import { applyChatConversationsAtom, chatConversationPagesAtom, chatSubscribedAtom, chatSubscribedSessionIdAtom, visibleChatConversationsAtom } from '../../src/atoms/chat-cache'
import { chatSessionIdAtom } from '../../src/atoms/ui'
import { api } from '../../src/lib/api-client'
import { chatEventSchema, conversationSchema } from '../../src/lib/chat/schemas'
import { mockConversations, mockSessionId } from './mock-data'

const adapter = api.defaults.adapter
afterEach(() => { api.defaults.adapter = adapter })

const [first, second] = mockConversations
const lastMessage = first.messages.at(-1)
const both = [first.id, second.id].sort()

function open() {
  const store = createStore()
  store.set(queryClientAtom, new QueryClient({ defaultOptions: { queries: { retry: false } } }))
  store.set(chatSessionIdAtom, mockSessionId)
  store.set(chatSubscribedSessionIdAtom, mockSessionId)
  store.set(chatSubscribedAtom, true)
  return { store, listed: () => store.get(visibleChatConversationsAtom).map(({ id }) => id).sort() }
}

// The list shows only the chats that have a last message, so one that the app cannot read must not count as none.
test.each([
  ['a link that the browser refuses', { linkPreview: { url: 'https://a%E2%84%B5b.com/', title: 'Example', description: null, thumbnail: null } }],
  ['a type of a newer server', { type: 'event' }],
])('a chat stays in the list when its last message has %s', async (_, odd) => {
  const conversation = { ...first, unreadCount: 1, revision: 2, lastMessage: { ...lastMessage, ...odd } }
  api.defaults.adapter = async (config) => ({ data: { status: 'success', data: [conversation, second], page: { nextCursor: null, hasMore: false } }, status: 200, statusText: 'OK', headers: {}, config })
  const loaded = open()
  const stop = loaded.store.sub(chatConversationPagesAtom, () => {})
  for (let i = 0; i < 100 && loaded.store.get(chatConversationPagesAtom).isPending; i++) await Bun.sleep(5)
  expect(loaded.listed()).toEqual(both)
  stop()

  const live = open()
  live.store.set(applyChatConversationsAtom, [first, second])
  const event = chatEventSchema(z.object({ conversation: conversationSchema })).parse({ version: 1, eventId: crypto.randomUUID(), occurredAt: new Date().toISOString(), sessionId: mockSessionId, data: { conversation } })
  live.store.set(applyChatConversationsAtom, [event.data.conversation])
  expect(live.listed()).toEqual(both)
})
