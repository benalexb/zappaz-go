import '../support/pt-br'
import { QueryClient } from '@tanstack/react-query'
import { createStore, Provider } from 'jotai'
import { queryClientAtom } from 'jotai-tanstack-query'
import { act, createElement } from 'react'
import { createRoot } from 'react-dom/client'
import {
  apiChatConversationsAtom,
  applyChatConversationsAtom,
  chatKeys,
  chatLiveCacheAtom,
  chatSubscribedAtom,
  chatSubscribedSessionIdAtom,
} from '../../src/atoms/chat-cache'
import { chatLabelKeys } from '../../src/atoms/chat-labels'
import {
  chatBulkLabelsOpenAtom,
  chatConversationSelectionAtom,
  chatLabelTargetAtom,
  chatSessionIdAtom,
} from '../../src/atoms/ui'
import BulkLabelsDialog from '../../src/components/chat/bulk-labels-dialog'
import LabelEditorDialog from '../../src/components/chat/label-editor-dialog'
import { api } from '../../src/lib/api-client'
import { mockConversations, mockSessionId } from './mock-data'

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })
const results: { name: string; ok: boolean; error?: string }[] = []
const label = (id: string, name: string) => ({ id: `00000000-0000-4000-8000-000000000${id}`, sessionId: mockSessionId, name, description: '', color: '#14b8a6' })
const kept = label('801', 'Kept')
const added = label('802', 'Added')
const removed = label('803', 'Removed')
let labels = [kept, added, removed]
let conversations = mockConversations.slice(0, 2)
let writes: string[][] = []
let failCatalog = false
const store = createStore()
const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity }, mutations: { retry: false } } })
store.set(queryClientAtom, client)
store.set(chatSessionIdAtom, mockSessionId)
store.set(chatSubscribedAtom, true)
store.set(chatSubscribedSessionIdAtom, mockSessionId)
api.defaults.adapter = async (config) => {
  const reply = (data: unknown) => ({ config, data, headers: {}, status: 200, statusText: 'OK' })
  if (config.url?.endsWith('/conversation-labels') && failCatalog) throw new Error('Catalog unavailable')
  if (config.url?.endsWith('/conversation-labels')) return reply({ status: 'success', data: labels })
  if (config.url?.endsWith('/conversations')) return reply({ status: 'success', data: conversations, page: { hasMore: false, nextCursor: null } })
  const id = config.url?.split('/conversations/')[1]?.split('/')[0]
  const conversation = conversations.find((item) => item.id === id)
  assert(conversation, `unexpected request ${config.url}`)
  if (config.method !== 'put') return reply({ status: 'success', data: conversation })
  const { labelIds } = JSON.parse(config.data) as { labelIds: string[] }
  writes.push(labelIds)
  // The server answers 404 when one label is not in the session.
  if (labelIds.some((item) => !labels.some((known) => known.id === item))) throw new Error('Label not found in this session')
  const saved = { ...conversation, labelIds, revision: conversation.revision + 1 }
  conversations = conversations.map((item) => item.id === id ? saved : item)
  return reply({ status: 'success', data: saved })
}
const root = createRoot(document.body.appendChild(document.createElement('div')))
await act(async () => root.render(createElement(Provider, { store }, createElement(LabelEditorDialog), createElement(BulkLabelsDialog))))

function assert(value: unknown, message: string): asserts value {
  if (!value) throw new Error(message)
}
const settle = () => act(async () => { await new Promise((resolve) => setTimeout(resolve, 50)) })
const refreshCatalog = () => client.invalidateQueries({ queryKey: chatLabelKeys.list(mockSessionId) })
const publish = () => {
  store.set(applyChatConversationsAtom, conversations)
  return refreshCatalog()
}
const openEditor = async () => {
  await act(async () => store.set(chatLabelTargetAtom, conversations[0].id))
  await settle()
}
const openBulk = async () => {
  await act(async () => {
    store.set(chatConversationSelectionAtom, { sessionId: mockSessionId, ids: conversations.map((item) => item.id) })
    store.set(chatBulkLabelsOpenAtom, true)
  })
  await settle()
}
const reset = async (labelIds: string[]) => {
  labels = [kept, added, removed]
  writes = []
  conversations = conversations.map((item) => ({ ...item, labelIds, revision: item.revision + 1 }))
  await act(async () => {
    store.set(chatLiveCacheAtom, { contacts: [], conversations, messages: [] })
    await publish()
  })
}
/** What another tab's deletion does here: the catalog and the conversations arrive without the label. */
const removeElsewhere = async () => {
  labels = [kept, added]
  conversations = conversations.map((item) => ({ ...item, labelIds: item.labelIds.filter((id) => id !== removed.id), revision: item.revision + 1 }))
  await act(publish)
  await settle()
  assert(!document.querySelector('[role=dialog]')?.textContent?.includes(removed.name), 'deleted label still listed')
}
const toggle = async (name: string) => {
  const row = [...document.querySelectorAll('[role=dialog] label')].find((item) => item.textContent === name)
  const box = row?.querySelector('input')
  assert(box, `missing checkbox ${name}`)
  await act(async () => box.click())
}
const submit = () => {
  const button = document.querySelector<HTMLButtonElement>('[role=dialog] button[type=submit]')
  assert(button, 'missing submit')
  return button
}
const save = async () => {
  await act(async () => submit().click())
  await settle()
}
const check = async (name: string, run: () => Promise<void>) => {
  try { await run(); results.push({ name, ok: true }) }
  catch (error) { results.push({ name, ok: false, error: String(error) }) }
  // The next check starts with both dialogs closed, also after a failure.
  failCatalog = false
  await act(async () => {
    store.set(chatLabelTargetAtom, null)
    store.set(chatBulkLabelsOpenAtom, false)
    store.set(chatConversationSelectionAtom, null)
  })
  await settle()
}
const expectWrites = (expected: string[][]) =>
  assert(JSON.stringify(writes) === JSON.stringify(expected), `writes ${JSON.stringify(writes)}`)

await check('editor saves the other changes after a linked label is deleted elsewhere', async () => {
  await reset([kept.id, removed.id])
  await openEditor()
  await removeElsewhere()
  assert(submit().disabled, 'the deletion alone counts as a change')
  await toggle(added.name)
  await save()
  expectWrites([[kept.id, added.id]])
  assert(store.get(chatLabelTargetAtom) === null, 'editor stayed open')
})
await check('editor drops a label that was checked but not saved', async () => {
  await reset([kept.id])
  await openEditor()
  await toggle(removed.name)
  assert(!submit().disabled, 'change not detected')
  await removeElsewhere()
  assert(submit().disabled, 'a deleted label counts as a change')
})
await check('editor keeps a linked label that the catalog does not list yet', async () => {
  await reset([kept.id, removed.id])
  labels = [kept, added]
  await act(publish)
  await openEditor()
  await toggle(added.name)
  labels = [kept, added, removed]
  await act(async () => submit().click())
  await settle()
  assert(writes.length === 1 && writes[0].includes(removed.id), `label unlinked: ${JSON.stringify(writes)}`)
})
await check('bulk dialog drops a change to a label deleted elsewhere', async () => {
  await reset([])
  await openBulk()
  await toggle(removed.name)
  assert(!submit().disabled, 'change not detected')
  await toggle(added.name)
  await removeElsewhere()
  await save()
  expectWrites([[added.id], [added.id]])
  assert(store.get(chatBulkLabelsOpenAtom) === false, 'bulk dialog stayed open')
})
await check('editor keeps a label that was created and linked elsewhere while it was open', async () => {
  await reset([])
  labels = [kept, added]
  await act(publish)
  await openEditor()
  labels = [kept, added, removed]
  conversations = conversations.map((item) => ({ ...item, labelIds: [removed.id], revision: item.revision + 1 }))
  await act(publish)
  await settle()
  assert(submit().disabled, 'a link made elsewhere counts as a change')
  await toggle(added.name)
  await save()
  expectWrites([[removed.id, added.id]])
})
await check('editor does not send a deleted label before the conversation is refreshed', async () => {
  await reset([kept.id, removed.id])
  await openEditor()
  labels = [kept, added]
  conversations = conversations.map((item) => ({ ...item, labelIds: [kept.id], revision: item.revision + 1 }))
  await act(refreshCatalog)
  await settle()
  await toggle(added.name)
  await save()
  expectWrites([[kept.id, added.id]])
})
await check('editor stays open when a refresh drops its conversation from the list', async () => {
  await reset([kept.id])
  await openEditor()
  await toggle(added.name)
  const all = conversations
  conversations = conversations.slice(1)
  await act(async () => {
    store.set(chatLiveCacheAtom, { contacts: [], conversations: [], messages: [] })
    await client.invalidateQueries({ queryKey: chatKeys.conversations(mockSessionId).slice(0, 3) })
  })
  await settle()
  conversations = all
  assert(!store.get(apiChatConversationsAtom).some((item) => item.id === all[0].id), 'conversation still listed')
  await save()
  expectWrites([[kept.id, added.id]])
})
for (const [dialog, open] of [['editor', openEditor], ['bulk dialog', openBulk]] as const)
  await check(`${dialog} keeps unsaved choices when the catalog refresh fails`, async () => {
    await reset([])
    await open()
    await toggle(added.name)
    failCatalog = true
    await act(refreshCatalog)
    await settle()
    assert(document.querySelector('[role=dialog] [role=alert]'), 'the failure is not shown')
    failCatalog = false
    await act(refreshCatalog)
    await settle()
    assert(!document.querySelector('[role=dialog] [role=alert]'), 'the failure is still shown')
    await save()
    assert(writes[0]?.join() === added.id, `choice lost: ${JSON.stringify(writes)}`)
  })
await act(async () => root.unmount())
client.clear()
document.body.textContent = JSON.stringify(results)
