import '../support/pt-br'
import { QueryClient } from '@tanstack/react-query'
import { createStore, Provider, useAtomValue } from 'jotai'
import { queryClientAtom } from 'jotai-tanstack-query'
import { act } from 'react'
import { createRoot } from 'react-dom/client'
import {
  applyChatMessagesAtom,
  chatLiveCacheAtom,
  chatSessionStateAtom,
  chatSubscribedAtom,
  chatSubscribedSessionIdAtom,
  selectedChatAtom,
} from '../../src/atoms/chat-cache'
import { mediaKeys } from '../../src/atoms/media'
import { quickMessageKeys } from '../../src/atoms/quick-messages'
import { chatEditMessageAtom, chatSessionIdAtom, selectedChatIdAtom } from '../../src/atoms/ui'
import ConversationPanel from '../../src/components/chat/conversation-panel'
import EditMessageDialog from '../../src/components/chat/messages/edit-message-dialog'
import { api } from '../../src/lib/api-client'
import { emojiData } from '../../src/lib/chat/emoji-data'
import type { ChatConversation } from '../../src/lib/chat/types'
import { mockConversations, mockMessage, mockSessionId } from './mock-data'

;(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true
// Chrome paints no frames under virtual time.
window.requestAnimationFrame = (run) => window.setTimeout(() => run(performance.now()), 0)
const results: { name: string; ok: boolean; error?: string }[] = []
async function check(name: string, fn: () => Promise<void>) { try { await fn(); results.push({ name, ok: true }) } catch (error) { results.push({ name, ok: false, error: String(error) }) } }
function assert(value: unknown, message: string): asserts value { if (!value) throw new Error(message) }
function equal(actual: unknown, expected: unknown, message: string) {
  if (JSON.stringify(actual) !== JSON.stringify(expected)) throw new Error(`${message}: ${JSON.stringify(actual)}`)
}

const [privateChat, other] = mockConversations
const groupId = '00000000-0000-4000-8000-000000000900'
const person = (jid: string, name: string | null) => ({ sender: { jid, name } })
const groupMessages = [
  mockMessage(901, groupId, { ...person('1001@lid', 'Zé'), text: 'Bom dia @1002 e @1005', mentions: ['1002@lid', '1005@lid'] }),
  mockMessage(902, groupId, { ...person('1001@lid', 'Zé'), text: 'Segunda mensagem' }),
  mockMessage(903, groupId, { ...person('1002@lid', 'Beatriz'), text: 'Oi', replyTo: { messageRecordId: null, messageId: 'fora', senderJid: '1001@lid', fromMe: null, type: 'text', text: 'Chama a @1002', contacts: [], media: null } }),
  mockMessage(904, groupId, { fromMe: true, sender: { jid: null, name: null }, text: 'Combinado @1002 e @1009', mentions: ['1002@lid', '1009@lid'], status: 'read' }),
]
const group: ChatConversation = { ...other, id: groupId, jid: '120363000000000001@g.us', displayName: 'Vendas', contactId: null, contact: null, isGroup: true, unreadCount: 0, lastMessage: groupMessages[2], messages: groupMessages }
const member = (jid: string, name: string | null, extra = {}) => ({ jid, name, phoneNumber: null, lid: jid, isAdmin: false, isMe: false, ...extra })
const members = [
  member('1001@lid', 'José Silva', { phoneNumber: '5511900000001', isAdmin: true }),
  member('1002@lid', null),
  member('1003@lid', 'Maria', { phoneNumber: '5511900000003' }),
  member('1004@lid', 'Maria', { phoneNumber: '5511900000004' }),
  member('1005@lid', 'Eu', { isMe: true }),
]
const requests: { method: string; url: string; data?: unknown }[] = []
api.defaults.adapter = async (config) => {
  const url = config.url ?? ''
  const method = config.method ?? 'get'
  requests.push({ method, url, data: config.data && JSON.parse(config.data) })
  const reply = (data: unknown) => ({ data: { status: 'success', ...(data as object) }, status: 200, statusText: 'OK', headers: {}, config })
  const page = { nextCursor: null, hasMore: false }
  if (url.endsWith('/settings')) return reply({ data: { translateIncoming: false, readingLanguage: null, translateOutgoing: false, writingLanguage: null, hasOriginals: false, hasTranscripts: false } })
  if (url.endsWith('/members')) {
    return reply({ data: members })
  }
  if (method === 'patch') return reply({ data: { ...groupMessages[3], text: JSON.parse(config.data).text, mentions: JSON.parse(config.data).mentions, revision: 2 } })
  if (url.endsWith('/messages')) return reply({ data: url.includes(groupId) ? groupMessages : privateChat.messages, page, boundaries: { first: null, last: null } })
  if (url.endsWith('/conversations')) return reply({ data: [group, privateChat].map(({ messages: _messages, ...item }) => item), page })
  if (url.includes('/conversations/')) { const { messages: _messages, ...item } = url.includes(groupId) ? group : privateChat; return reply({ data: item }) }
  return reply({ data: [] })
}

const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } })
client.setQueryData(quickMessageKeys.list(mockSessionId), [{ id: '00000000-0000-4000-8000-000000000950', sessionId: mockSessionId, name: 'Ok', command: 'ok', message: 'Tudo certo', createdAt: '2026-01-01T00:00:00.000Z', updatedAt: '2026-01-01T00:00:00.000Z' }])
client.setQueryData(mediaKeys.limits, { maxFileSizeMb: 10, maxFileSizeBytes: 10 * 1024 * 1024 })
const store = createStore()
store.set(queryClientAtom, client)
store.set(chatSessionIdAtom, mockSessionId)
store.set(chatSubscribedSessionIdAtom, mockSessionId)
store.set(chatSubscribedAtom, true)
store.set(chatSessionStateAtom, { connected: true, enabled: true, syncStatus: 'idle' })
store.set(selectedChatIdAtom, groupId)

const sends: { text: string; file?: string; mentions?: string[] }[] = []
let accept = true
function App() {
  return (
    <Provider store={store}>
      <Page />
    </Provider>
  )
}
function Page() {
  const conversation = useAtomValue(selectedChatAtom)
  return (
    <>
      <EditMessageDialog conversation={conversation} />
      <ConversationPanel conversation={conversation} onBack={() => {}} onSend={(text, file, _voice, mentions) => { sends.push({ text, file: file?.name, mentions }); return accept }} />
    </>
  )
}
const root = createRoot(document.body.appendChild(document.createElement('div')))
const settle = () => act(async () => { await new Promise((resolve) => setTimeout(resolve, 30)) })
await act(async () => root.render(<App />))
await settle()
await settle()

function field(label = 'Mensagem') { const element = document.querySelector<HTMLTextAreaElement>(`textarea[aria-label="${label}"]`); assert(element, `missing field ${label}`); return element }
async function type(element: HTMLTextAreaElement, value: string, caret = value.length) {
  await act(async () => {
    element.focus()
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')?.set?.call(element, value)
    element.setSelectionRange(caret, caret)
    element.dispatchEvent(new Event('input', { bubbles: true }))
  })
  await settle()
}
async function key(element: Element, name: string, options: KeyboardEventInit = {}) {
  await act(async () => { element.dispatchEvent(new KeyboardEvent('keydown', { key: name, bubbles: true, cancelable: true, ...options })) })
  await settle()
}
async function click(label: string) {
  const element = [...document.querySelectorAll<HTMLElement>('button,[role="menuitem"]')].find((item) => item.getAttribute('aria-label') === label || item.textContent === label)
  assert(element, `missing button ${label}`)
  await act(async () => { element.click() })
  await settle()
}
const options = () => [...document.querySelectorAll('[cmdk-item]')].map((item) => item.textContent)
const alert = () => document.querySelector('[role="alert"]')
const load = emojiData['pt-BR']
let asked = 0

await check('the names load with the first search, and a failure can be repeated', async () => {
  emojiData['pt-BR'] = async () => { asked++; throw new Error('offline') }
  await type(field(), 'oi :')
  await type(field(), 'oi :D')
  equal([asked, options()], [0, []], 'loaded without a search')
  await type(field(), 'oi :ok')
  assert(asked === 1 && alert(), 'missing error')
  await key(field(), 'Enter')
  equal(sends.map(({ text }) => text), ['oi :ok'], 'Enter without emojis did not send')
  await type(field(), 'oi :ok')
  assert(asked === 2 && alert(), 'a new search did not ask again')
  let finish = () => {}
  emojiData['pt-BR'] = async () => { await new Promise<void>((resolve) => { finish = resolve }); return load() }
  await click('Tentar novamente')
  assert(document.querySelector('[cmdk-list] [role="status"]')?.textContent === 'Carregando emojis…', 'missing loading state')
  await key(field(), 'Enter')
  equal(sends.length, 1, 'sent while the names load')
  await act(async () => finish())
  await settle()
  equal(options()[0], '👌sinal de ok', 'emojis after the retry')
  sends.length = 0
})
await check('Enter inserts the emoji at the caret and does not send', async () => {
  await type(field(), 'Oi :cora depois', 'Oi :cora'.length)
  equal(options().length, 20, 'limit')
  assert(field().getAttribute('aria-expanded') === 'true' && document.getElementById(field().getAttribute('aria-activedescendant') ?? '')?.textContent === '❤️coração vermelho', 'combobox state')
  await key(field(), 'Enter', { isComposing: true })
  assert(options().length === 20 && field().value === 'Oi :cora depois', 'IME chose')
  await key(field(), 'Enter')
  equal([field().value, field().selectionStart, sends.length], ['Oi ❤️ depois', 'Oi ❤️'.length, 0], 'after the choice')
  assert(document.activeElement === field() && !options().length && field().getAttribute('aria-expanded') === 'false', 'focus or menu after the choice')
  await key(field(), 'Enter')
  equal(sends.at(-1)?.text, 'Oi ❤️ depois', 'sent')
})
await check('arrows and the mouse choose another emoji', async () => {
  await type(field(), ':cora')
  const second = options()[1]
  await key(field(), 'ArrowDown')
  await key(field(), 'Enter')
  assert(field().value.length > 0 && second?.startsWith(field().value), `second: ${field().value} ${second}`)
  await type(field(), ':cora')
  await act(async () => document.querySelectorAll<HTMLElement>('[cmdk-item]')[3]?.click())
  await settle()
  assert(field().value && !field().value.includes(':'), 'click')
})
await check('the closing colon inserts a whole name', async () => {
  await type(field(), 'viva :tada')
  await type(field(), 'viva :tada:')
  equal([field().value, field().selectionStart], ['viva 🎉', 'viva 🎉'.length], 'after the colon')
  await type(field(), ':joy fim', 4)
  await type(field(), ':joy: fim', 5)
  equal([field().value, field().selectionStart], ['😂 fim', 2], 'in the middle')
  await type(field(), ':joy fim', 4)
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')?.set?.call(field(), ':joy: fim')
    field().setSelectionRange(5, 5)
    field().dispatchEvent(new Event('input', { bubbles: true }))
    equal([field().value, field().selectionStart], ['😂 fim', 2], 'the caret waited for a frame')
  })
  await type(field(), ':tad')
  await type(field(), ':tad:')
  equal(field().value, ':tad:', 'part of a name')
  await type(field(), '')
  await type(field(), 'cole :tada:')
  equal(field().value, 'cole :tada:', 'pasted text')
  await type(field(), ':tada')
  await key(field(), 'Escape')
  await type(field(), ':tada:')
  equal(field().value, ':tada:', 'after Escape')
})
await check('an emoji can follow another one, and a number is sent as typed', async () => {
  await type(field(), ':heart')
  await type(field(), ':heart:')
  await type(field(), '❤️:heart')
  await type(field(), '❤️:heart:')
  equal(field().value, '❤️❤️', 'two hearts')
  for (const text of ['Total :50', 'R$:100']) {
    await type(field(), text)
    await key(field(), 'Enter')
    equal(sends.at(-1)?.text, text, 'number')
  }
  await type(field(), ':100')
  await type(field(), ':100:')
  equal(field().value, '💯', 'the known number')
})
await check('a word that a phone keyboard is composing stays', async () => {
  await type(field(), ':tada')
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')?.set?.call(field(), ':tada:')
    field().dispatchEvent(new InputEvent('input', { bubbles: true, isComposing: true }))
  })
  equal(field().value, ':tada:', 'replaced while composing')
})
await check('ordinary text, Escape and a click in the text leave the message alone', async () => {
  for (const text of ['às 10:30', 'https://ok', ':D', ':-)', 'nota:ok', ':zzzz']) {
    await type(field(), text)
    assert(!options().length, `opened for ${text}`)
    await key(field(), 'Enter')
    equal(sends.at(-1)?.text, text, 'plain text')
  }
  await type(field(), ':ok')
  await key(field(), 'Escape')
  assert(!options().length && field().value === ':ok', 'Escape')
  await type(field(), ':okk')
  await type(field(), ':ok')
  assert(!options().length, 'reopened after Escape')
  await type(field(), ':')
  await type(field(), ':ok')
  assert(options().length, 'a new search did not open')
  await act(async () => { field().setSelectionRange(1, 1); field().dispatchEvent(new KeyboardEvent('keyup', { key: 'ArrowLeft', bubbles: true })) })
  await settle()
  assert(!options().length, 'open away from the caret')
})
await check('the lists for / and @ still open, one at a time', async () => {
  await type(field(), '/ok')
  equal(options(), ['/okOkTudo certo'], 'quick messages')
  await type(field(), '@jo')
  equal(options(), ['JSJosé Silva+5511900000001'], 'members')
  await key(field(), 'Enter')
  await type(field(), `${field().value}:joia`)
  equal(options()[0], '👍polegar para cima', 'emoji after a mention')
  await key(field(), 'Enter')
  await key(field(), 'Enter')
  equal(sends.at(-1), { text: '@1001 👍', mentions: ['1001@lid'] }, 'the mention was lost')
})
await check('emojis work after an @ whose members did not load', async () => {
  const members_ = client.getQueryCache().getAll().find(({ queryKey }) => queryKey.includes('members'))
  assert(members_, 'missing members query')
  const before = { ...members_.state }
  await act(async () => members_.setState({ ...before, data: undefined, status: 'error', error: new Error('offline') }))
  await type(field(), 'oi @jo')
  assert(alert(), 'missing error of the members')
  await type(field(), 'oi @jo :fogo')
  equal([!!alert(), options()[0]], [false, '🔥fogo'], 'emojis behind the error')
  await key(field(), 'Enter')
  equal(field().value, 'oi @jo 🔥', 'chosen')
  await act(async () => members_.setState(before))
})
await check('a text without room keeps the name', async () => {
  const full = `${'a'.repeat(4092)} :br`
  await type(field(), full)
  await key(field(), 'Enter')
  equal(field().value === full, true, 'changed')
  assert(options().length, 'menu closed')
  await type(field(), '')
})
await check('a caption takes an emoji, and Escape keeps the files', async () => {
  const input = document.querySelector<HTMLInputElement>('input[type="file"]')
  assert(input, 'missing file input')
  const files = new DataTransfer()
  files.items.add(new File(['x'], 'nota.txt', { type: 'text/plain' }))
  input.files = files.files
  await act(async () => { input.dispatchEvent(new Event('change', { bubbles: true })) })
  await settle()
  const caption = field('Legenda do arquivo')
  await type(caption, 'Foto :fogo')
  await key(caption, 'Escape')
  assert(!document.querySelector('[role="dialog"]') && !options().length, 'Escape closed the files')
  await type(caption, '')
  await type(caption, 'Foto :fogo')
  await key(caption, 'Enter')
  equal(caption.value, 'Foto 🔥', 'caption')
  await type(caption, 'Foto 🔥 :tada')
  await type(caption, 'Foto 🔥 :tada:')
  await click('Enviar 1 arquivo')
  equal(sends.at(-1)?.text, 'Foto 🔥 🎉', 'sent caption')
})
await check('the edit field takes an emoji, and Escape keeps the dialog', async () => {
  await act(async () => store.set(chatEditMessageAtom, groupMessages[3]))
  await settle()
  const text = document.querySelector<HTMLTextAreaElement>('[role="dialog"] textarea')
  assert(text, 'missing edit field')
  await type(text, 'Combinado @Beatriz :fogo')
  await key(text, 'Escape')
  assert(document.querySelector('[role="dialog"]') && !options().length, 'Escape closed the dialog')
  await type(text, 'Combinado @Beatriz ')
  await type(text, 'Combinado @Beatriz :fogo')
  await key(text, 'Enter')
  equal(text.value, 'Combinado @Beatriz 🔥', 'chosen in the edit')
  await type(text, 'Combinado @Beatriz 🔥:tada')
  await type(text, 'Combinado @Beatriz 🔥:tada:')
  equal(text.value, 'Combinado @Beatriz 🔥🎉', 'closing colon in the edit')
  await key(text, 'Enter', { repeat: true })
  assert(document.querySelector('[role="dialog"]') && !requests.some(({ method }) => method === 'patch'), 'a held Enter saved')
  await key(text, 'Enter')
  equal(requests.find(({ method }) => method === 'patch')?.data, { text: 'Combinado @1002 🔥🎉', mentions: ['1002@lid'] }, 'saved edit')
})
await act(async () => root.unmount())
store.set(chatLiveCacheAtom, { contacts: [], conversations: [], messages: [] })
client.clear()
document.body.textContent = JSON.stringify(results)
