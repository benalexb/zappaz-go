import '../support/pt-br'
import { QueryClient } from '@tanstack/react-query'
import { AxiosError } from 'axios'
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
import { chatDraftMentionsAtom, chatDraftsAtom, chatEditMessageAtom, chatRepliesAtom, chatSessionIdAtom, selectedChatIdAtom } from '../../src/atoms/ui'
import ConversationList from '../../src/components/chat/conversation-list'
import ConversationPanel from '../../src/components/chat/conversation-panel'
import EditMessageDialog from '../../src/components/chat/messages/edit-message-dialog'
import { api } from '../../src/lib/api-client'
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
let membersFail = true
const requests: { method: string; url: string; data?: unknown }[] = []
api.defaults.adapter = async (config) => {
  const url = config.url ?? ''
  const method = config.method ?? 'get'
  requests.push({ method, url, data: config.data && JSON.parse(config.data) })
  const reply = (data: unknown) => ({ data: { status: 'success', ...(data as object) }, status: 200, statusText: 'OK', headers: {}, config })
  const page = { nextCursor: null, hasMore: false }
  if (url.endsWith('/settings')) return reply({ data: { translateIncoming: false, readingLanguage: null, translateOutgoing: false, writingLanguage: null, hasOriginals: false, hasTranscripts: false } })
  if (url.endsWith('/members')) {
    if (membersFail) throw new AxiosError('Conflict', '409', config, undefined, { data: { status: 'error', code: 'SESSION_NOT_CONNECTED', message: 'Session is disconnected' }, status: 409, statusText: 'Conflict', headers: {}, config })
    return reply({ data: members })
  }
  if (method === 'patch') return reply({ data: { ...groupMessages[3], text: JSON.parse(config.data).text, mentions: JSON.parse(config.data).mentions, revision: 2 } })
  if (url.endsWith('/messages')) return reply({ data: url.includes(groupId) ? groupMessages : privateChat.messages, page, boundaries: { first: null, last: null } })
  if (url.endsWith('/conversations')) return reply({ data: [group, privateChat].map(({ messages: _messages, ...item }) => item), page })
  if (url.includes('/conversations/')) { const { messages: _messages, ...item } = url.includes(groupId) ? group : privateChat; return reply({ data: item }) }
  return reply({ data: [] })
}
const memberRequests = () => requests.filter(({ url }) => url.endsWith('/members')).length

const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
client.setQueryData(quickMessageKeys.list(mockSessionId), [])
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
      <ConversationList conversations={[group, privateChat]} selectedId={groupId} onSelect={() => {}} />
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
const marks = (root: ParentNode = document) => [...root.querySelectorAll('[data-slot="mention"]')].map((item) => item.textContent)
const bubble = (id: number) => { const element = document.querySelector(`[data-message-id="${groupMessages[id].id}"]`); assert(element, 'missing message'); return element }

await check('members that cannot be loaded show the error and load on retry', async () => {
  assert(memberRequests() === 1, `members requested ${memberRequests()} times`)
  await type(field(), 'oi @')
  assert(document.querySelector('[role="alert"]'), 'missing error')
  await key(field(), 'Enter')
  equal(sends.map(({ text }) => text), ['oi @'], 'Enter without members did not send')
  await type(field(), 'oi @')
  membersFail = false
  await click('Tentar novamente')
  equal(options(), ['BBeatriz', 'JSJosé Silva+5511900000001', 'MMaria (5511900000003)', 'MMaria (5511900000004)'], 'members')
  sends.length = 0
})
await check('the header and the messages of a group show people', async () => {
  assert(document.body.textContent?.includes('5 membros'), 'missing member count')
  equal(marks(bubble(0)), ['@Beatriz', '@Você'], 'mentions of the message')
  assert(bubble(0).textContent?.includes('José Silva') , 'missing sender')
  equal([0, 1, 2, 3].map((id) => bubble(id).querySelectorAll('p[aria-hidden="true"]').length), [1, 0, 1, 0], 'sender lines')
  equal(marks(bubble(2)), ['@Beatriz'], 'mention in a quote')
  assert(bubble(2).querySelector('button')?.textContent?.startsWith('José Silva'), 'quote author')
  equal(marks(bubble(3)), ['@Beatriz', '@1009'], 'unknown member keeps the number')
  assert(bubble(3).querySelector('svg[aria-label="Enviada"]'), `read by one member: ${bubble(3).querySelector('[data-slot="message-metadata"] svg')?.outerHTML}`)
  assert(document.querySelector('aside')?.textContent?.includes('Beatriz: Oi'), `preview without sender: ${document.querySelector('aside')?.textContent}`)
})
await check('keyboard chooses a member and the send has the number', async () => {
  await type(field(), 'Olá @jose')
  equal(options().length, 1, 'accents not ignored')
  assert(field().getAttribute('aria-expanded') === 'true' && field().getAttribute('aria-activedescendant'), 'combobox state')
  await key(field(), 'Enter', { isComposing: true })
  assert(sends.length === 0 && options().length === 1, 'IME chose or sent')
  await key(field(), 'Enter')
  equal(field().value, 'Olá @José Silva ', 'text after the choice')
  assert(document.activeElement === field() && options().length === 0 && sends.length === 0, 'focus or menu after the choice')
  equal(store.get(chatDraftMentionsAtom), { [`${mockSessionId}/${groupId}`]: [{ jid: '1001@lid', label: 'José Silva' }] }, 'chosen members of the draft')
  accept = false
  await key(field(), 'Enter')
  equal(sends.at(-1), { text: 'Olá @1001 ', mentions: ['1001@lid'] }, 'sent')
  equal(field().value, 'Olá @José Silva ', 'an unconfirmed send lost the draft')
  accept = true
  await key(field(), 'Enter')
  equal(sends.at(-1), { text: 'Olá @1001 ', mentions: ['1001@lid'] }, 'sent again')
  equal([field().value, store.get(chatDraftMentionsAtom)], ['', {}], 'draft after the send')
  await type(field(), 'Olá @')
  equal(options().length, 4, 'the next message did not open the members in the same place')
})
await check('arrows, the mouse and members with the same name', async () => {
  await type(field(), 'veja @maria depois', 'veja @maria'.length)
  equal(options().length, 2, 'both Marias')
  await key(field(), 'ArrowDown')
  await key(field(), 'Enter')
  equal([field().value, field().selectionStart], ['veja @Maria (5511900000004) depois', 'veja @Maria (5511900000004) '.length], 'insertion in the middle')
  await type(field(), `${field().value} @be`)
  await act(async () => document.querySelector<HTMLElement>('[cmdk-item]')?.click())
  await settle()
  await key(field(), 'Enter')
  equal(sends.at(-1), { text: 'veja @1004 depois @1002 ', mentions: ['1004@lid', '1002@lid'] }, 'two mentions')
})
await check('Escape, a click in the text, an email and unknown names leave the text alone', async () => {
  await type(field(), '@ma')
  await key(field(), 'Escape')
  assert(!options().length && field().value === '@ma', 'Escape')
  await type(field(), '@mar')
  assert(!options().length, 'reopened after Escape')
  await type(field(), '@')
  equal(options().length, 4, 'deleting back to the @ did not open the members')
  await type(field(), '')
  await type(field(), '@ma')
  assert(options().length === 2, 'a new @ did not open')
  await act(async () => { field().setSelectionRange(1, 1); field().dispatchEvent(new KeyboardEvent('keyup', { key: 'ArrowLeft', bubbles: true })) })
  await settle()
  assert(!options().length, 'open away from the caret')
  await type(field(), 'ana@jose')
  assert(!options().length, 'email opened the menu')
  await type(field(), 'ver @ninguem')
  assert(!options().length, 'no match')
  await key(field(), 'Enter')
  equal(sends.at(-1), { text: 'ver @ninguem', mentions: [] }, 'plain text')
})
await check('a caption keeps the members of the draft and accepts others', async () => {
  await type(field(), 'Foto @jo')
  await key(field(), 'Enter')
  const input = document.querySelector<HTMLInputElement>('input[type="file"]')
  assert(input, 'missing file input')
  const files = new DataTransfer()
  files.items.add(new File(['x'], 'nota.txt', { type: 'text/plain' }))
  input.files = files.files
  await act(async () => { input.dispatchEvent(new Event('change', { bubbles: true })) })
  await settle()
  const caption = field('Legenda do arquivo')
  equal(caption.value, 'Foto @José Silva ', 'caption')
  await type(caption, 'Foto @José Silva e @bea')
  assert(options().length === 1, 'no menu in the caption')
  await key(caption, 'Escape')
  assert(!document.querySelector('[role="dialog"]') && document.querySelector('textarea[aria-label="Legenda do arquivo"]'), 'Escape closed the files')
  await type(caption, 'Foto @José Silva e ')
  await type(caption, 'Foto @José Silva e @bea')
  await key(caption, 'Enter')
  await click('Enviar 1 arquivo')
  equal(sends.at(-1), { text: 'Foto @1001 e @1002 ', file: 'nota.txt', mentions: ['1001@lid', '1002@lid'] }, 'sent caption')
})
await check('the edit field shows names and saves numbers', async () => {
  await act(async () => store.set(chatEditMessageAtom, groupMessages[3]))
  await settle()
  const text = document.querySelector<HTMLTextAreaElement>('[role="dialog"] textarea')
  assert(text, 'missing edit field')
  equal(text.value, 'Combinado @Beatriz e @1009', 'text to edit')
  await type(text, 'Combinado @Beatriz, @1009 e @jo')
  await key(text, 'Escape')
  assert(document.querySelector('[role="dialog"]'), 'Escape closed the dialog with the menu open')
  await type(text, 'Combinado @Beatriz, @1009 e ')
  await type(text, 'Combinado @Beatriz, @1009 e @jo')
  await key(text, 'Enter')
  equal(text.value, 'Combinado @Beatriz, @1009 e @José Silva ', 'chosen in the edit')
  await key(text, 'Enter')
  equal(requests.find(({ method }) => method === 'patch')?.data, { text: 'Combinado @1002, @1009 e @1001 ', mentions: ['1002@lid', '1001@lid', '1009@lid'] }, 'saved edit')
  assert(!document.querySelector('[role="dialog"]'), 'dialog stayed open')
})
await check('messages without a known author keep their own names', async () => {
  const unknown = (id: number, name: string | null) => mockMessage(id, groupId, { ...person(group.jid, name), text: `Mensagem ${id}` })
  const imported = [unknown(911, 'Ana'), unknown(912, 'Beto'), unknown(913, 'Beto'), unknown(914, null)]
  await act(async () => store.set(applyChatMessagesAtom, imported))
  await settle()
  equal(imported.map(({ id }) => document.querySelector(`[data-message-id="${id}"] p[aria-hidden="true"]`)?.textContent ?? null), ['Ana', 'Beto', null, 'Contato'], 'names')
})
await check('the gallery names the member and the people in the caption', async () => {
  const image = mockConversations.flatMap(({ messages }) => messages).find(({ type }) => type === 'image')
  assert(image, 'missing image in the mock data')
  await act(async () => store.set(applyChatMessagesAtom, [{ ...image, id: '00000000-0000-4000-8000-000000000905', messageId: 'imagem', conversationId: groupId, ...person('1003@lid', 'Mari'), text: 'Veja @1002', mentions: ['1002@lid'] }]))
  await settle()
  await click('Abrir imagem na galeria')
  const gallery = document.querySelector('[data-slot="media-gallery"]')
  assert(gallery?.textContent?.includes('Veja @Beatriz') && gallery.querySelector('header')?.textContent?.includes('Maria'), `gallery: ${gallery?.textContent}`)
  await click('Fechar galeria')
})
await check('the reply bar names the member as the messages do', async () => {
  await act(async () => store.set(chatRepliesAtom, { [`${mockSessionId}/${groupId}`]: groupMessages[1] }))
  await settle()
  assert(document.querySelector('form [role="status"]')?.textContent?.includes('José Silva'), 'other name in the reply')
  await act(async () => store.set(chatRepliesAtom, {}))
})
await check('a send does not ask WhatsApp for the members again, and a private chat never does', async () => {
  const before = memberRequests()
  await act(async () => { await client.invalidateQueries({ queryKey: ['chat', mockSessionId] }) })
  equal(memberRequests(), before, 'members requested again')
  await act(async () => { store.set(selectedChatIdAtom, privateChat.id); store.set(chatDraftsAtom, {}) })
  await settle()
  await type(field(), 'oi @')
  assert(!options().length && !document.querySelector('[cmdk-root]'), 'menu in a private chat')
  equal(memberRequests(), before, 'members of a private chat')
})
await act(async () => root.unmount())
store.set(chatLiveCacheAtom, { contacts: [], conversations: [], messages: [] })
client.clear()
document.body.textContent = JSON.stringify(results)
