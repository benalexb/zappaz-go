import '../support/pt-br'
import { onlineManager, QueryClient } from '@tanstack/react-query'
import { AxiosError, CanceledError } from 'axios'
import { createStore, Provider, useAtomValue, useSetAtom } from 'jotai'
import { queryClientAtom } from 'jotai-tanstack-query'
import { act } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { MemoryRouter } from 'react-router'
import { Toaster } from 'sonner'
import { aiConnectionKeys } from '../../src/atoms/ai-connections'
import { applyChatMessagesAtom, chatConnectionStatusAtom, chatSessionStateAtom, chatSubscribedAtom, chatSubscribedSessionIdAtom, selectedChatAtom } from '../../src/atoms/chat-cache'
import { sendApiChatTextAtom } from '../../src/atoms/chat-send'
import { chatOriginalsEffectAtom } from '../../src/atoms/chat-stored'
import { applyOriginalsAtom, lateOriginalsEffectAtom } from '../../src/atoms/chat-writing'
import { mediaKeys } from '../../src/atoms/media'
import { quickMessageKeys } from '../../src/atoms/quick-messages'
import { chatDraftsAtom, chatDraftTranslationsAtom, chatSessionIdAtom, selectedChatIdAtom } from '../../src/atoms/ui'
import ConversationPanel from '../../src/components/chat/conversation-panel'
import { api } from '../../src/lib/api-client'
import type { AiConnection } from '../../src/lib/ai-connections'
import { chatKeys } from '../../src/lib/chat/merge'
import type { MessageDTO } from '../../src/lib/chat/schemas'
import type { TranslationSettings } from '../../src/lib/chat/translation'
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

const [chat, second] = mockConversations
const groupId = '00000000-0000-4000-8000-000000000900'
const group: ChatConversation = { ...second, id: groupId, jid: '120363000000000001@g.us', displayName: 'Vendas', contactId: null, contact: null, isGroup: true, unreadCount: 0, messages: [], lastMessage: null }
const chats = [{ ...chat, messages: [], lastMessage: null }, group]
const members = [{ jid: '100100@lid', name: 'Ana Paula', phoneNumber: null, lid: '100100@lid', isAdmin: false, isMe: false }]
const earlier = mockMessage(701, chat.id, { fromMe: true, status: 'read', text: 'Buenas', orderAt: '2026-10-31T11:00:00.000Z' })
const received = mockMessage(702, chat.id, { text: 'Hola', orderAt: '2026-10-31T11:01:00.000Z' })
const messages: MessageDTO[] = [earlier, received]
const typed: Record<string, string> = { [earlier.id]: 'Boa tarde *amigo*' }
const quickMessages = [{ id: '00000000-0000-4000-8000-000000000990', sessionId: mockSessionId, createdAt: '2026-10-31T12:00:00.000Z', updatedAt: '2026-10-31T12:00:00.000Z', command: 'preco', name: 'Preço', message: 'O preço é 10' }]
const off: TranslationSettings = { translateIncoming: false, readingLanguage: null, translateOutgoing: false, writingLanguage: null, hasOriginals: false, hasTranscripts: false }
const settings: Record<string, TranslationSettings> = { [chat.id]: { ...off, hasOriginals: true, hasTranscripts: false }, [groupId]: off }

type Request = { method: string; path: string; body: any }
let requests: Request[] = []
const refusals: Record<string, { status: number; code?: string }> = {}
let suggested: string | null = 'es-PY'
let draftAnswer: (text: string, language: string) => string | null = (text, language) => `${language}: ${text}`
const holds = new Map<string, Promise<void>>()
/** Holds the answers of the server to all changes, or only to those of one path. */
function holding(path = '') {
  let release = () => {}
  holds.set(path, new Promise<void>((resolve) => { release = resolve }))
  return async () => { holds.delete(path); release(); await settle() }
}
let htmlSettings = false
let aborted = false
let settingsHeld: Promise<void> | undefined
/** The server puts it before the text of a sent message. */
let signature = ''
let sent = 0
/** What was stored as typed, in this visit. */
const originals = () => requests.filter((item) => item.path.startsWith('originals/')).map((item) => item.body.text)
const to = (path: string) => requests.filter((item) => item.path === path).map((item) => item.body)
api.defaults.adapter = async (config) => {
  const url = config.url ?? ''
  const method = config.method ?? 'get'
  const [, id = '', path = ''] = url.match(/\/conversations\/([^/]+)\/?(.*)$/) ?? []
  const body = config.data ? JSON.parse(config.data) : undefined
  requests.push({ method, path, body })
  const reply = (data: unknown, more = {}) => ({ data: { status: 'success', data, ...more }, status: 200, statusText: 'OK', headers: {}, config })
  const page = { page: { nextCursor: null, hasMore: false } }
  const refusal = refusals[`${method} ${path.split('/')[0]}`]
  const hold = method !== 'get' && (holds.get('') ?? holds.get(path))
  if (hold)
    await Promise.race([hold, new Promise((_, reject) => config.signal?.addEventListener?.('abort', () => { aborted = true; reject(new CanceledError()) }))])
  if (refusal)
    throw new AxiosError('refused', undefined, config, null, { config, data: { status: 'error', code: refusal.code, message: 'technical text' }, status: refusal.status, statusText: '', headers: {} })
  if (path === 'settings') {
    if (method === 'get') await settingsHeld
    if (method === 'patch') settings[id] = { ...settings[id], ...body }
    if (htmlSettings) return { ...reply(null), data: '<!doctype html>' }
    return reply(settings[id])
  }
  if (path === 'suggested-language') return reply({ language: suggested })
  if (path === 'draft') return reply({ text: draftAnswer(body.text, body.language) })
  if (path === 'originals')
    return reply(body.messageIds.filter((item: string) => typed[item]).map((messageId: string) => ({ messageId, sent: messages.find((item) => item.id === messageId)?.text, text: typed[messageId] })))
  if (path.startsWith('originals/')) return reply({ messageId: path.slice(10), sent: messages.find((item) => item.id === path.slice(10))?.text, text: body.text })
  if (path === 'messages/text') {
    const message = mockMessage(800 + sent++, id, { fromMe: true, status: 'sent', text: signature + body.text, mentions: body.mentions ?? [], clientRequestId: body.clientRequestId, orderAt: `2026-10-31T13:00:${String(sent).padStart(2, '0')}.000Z` })
    messages.push(message)
    return reply(message)
  }
  if (path === 'messages') return reply(messages.filter((item) => item.conversationId === id).toReversed(), { ...page, boundaries: { first: null, last: null } })
  if (path === 'members') return reply(id === groupId ? members : [])
  if (id) return reply(chats.find((item) => item.id === id))
  if (url.endsWith('/conversations')) return reply(chats, page)
  return reply(url.includes('quick') ? quickMessages : [])
}

const connection: AiConnection = { id: 'a1', provider: 'openai', baseUrl: null, keyHint: '1234', model: 'gpt-6-luna', translates: true, transcriptionModel: 'gpt-transcribe', transcribes: true, needsKey: false }
const draftKey = `${mockSessionId}/${chat.id}`
let store: ReturnType<typeof createStore>
let root: Root | undefined
let client: QueryClient
function Page() {
  useAtomValue(lateOriginalsEffectAtom)
  useAtomValue(chatOriginalsEffectAtom)
  const conversation = useAtomValue(selectedChatAtom)
  const send = useSetAtom(sendApiChatTextAtom)
  return (
    <ConversationPanel conversation={conversation} onBack={() => {}} onSend={(text, file, voice, mentions, original) =>
      send({ conversationId: conversation?.id ?? '', text, file, voice, mentions, original })} />
  )
}
const settle = () => act(async () => { await new Promise((resolve) => setTimeout(resolve, 40)) })
/** As after a reload of the page: only what the browser and the server stored is left. */
async function start(id = chat.id) {
  await act(async () => root?.unmount())
  document.body.replaceChildren()
  client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } })
  client.setQueryData(quickMessageKeys.list(mockSessionId), quickMessages)
  client.setQueryData(mediaKeys.limits, { maxFileSizeMb: 10, maxFileSizeBytes: 10 * 1024 * 1024 })
  client.setQueryData(aiConnectionKeys.all, [connection])
  store = createStore()
  store.set(queryClientAtom, client)
  store.set(chatSessionIdAtom, mockSessionId)
  store.set(chatSubscribedSessionIdAtom, mockSessionId)
  store.set(chatSubscribedAtom, true)
  store.set(chatConnectionStatusAtom, 'open')
  store.set(chatSessionStateAtom, { connected: true, enabled: true, syncStatus: 'idle' })
  store.set(selectedChatIdAtom, id)
  root = createRoot(document.body.appendChild(document.createElement('div')))
  requests = []
  await act(async () => root?.render(<MemoryRouter><Provider store={store}><Page /><Toaster /></Provider></MemoryRouter>))
  await settle()
  await settle()
  if (preview()) await act(() => wait(600))
}

const field = () => { const element = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Mensagem"]'); assert(element, 'missing field'); return element }
const buttons = () => [...document.querySelectorAll<HTMLButtonElement>('button')]
const button = (name: string) => buttons().find((item) => item.getAttribute('aria-label') === name || item.textContent === name)
const text = () => document.body.innerText
const preview = () => document.querySelector<HTMLElement>('[data-slot="draft-translation"]')?.innerText.replace(/\s+/g, ' ') ?? null
const bubble = (index: number) => document.querySelectorAll<HTMLElement>('[data-message-id]')[index]
async function type(value: string) {
  await act(async () => {
    field().focus()
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')?.set?.call(field(), value)
    field().setSelectionRange(value.length, value.length)
    field().dispatchEvent(new Event('input', { bubbles: true }))
  })
  await settle()
}
async function enter(options: KeyboardEventInit = {}) {
  await press(options)
  // Long enough to have read the translation.
  if (preview()) await act(() => wait(600))
}
const wait = (time: number) => new Promise<void>((resolve) => setTimeout(resolve, time))
async function press(options: KeyboardEventInit = {}, element: Element = field()) {
  await act(async () => { element.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true, ...options })) })
  await settle()
}
async function click(name: string) {
  const element = button(name)
  assert(element, `missing button ${name}: ${buttons().map((item) => item.getAttribute('aria-label') ?? item.textContent)}`)
  await act(async () => element.click())
  await settle()
}
async function pick(name: string) {
  const items = [...document.querySelectorAll<HTMLElement>('[cmdk-item]')]
  const element = items.find((item) => item.textContent === name)
  assert(element, `missing language ${name}: ${items.map((item) => item.textContent)}`)
  await act(async () => element.click())
  await settle()
}
const listed = () => [...document.querySelectorAll('[cmdk-item]')].map((item) => item.textContent)
async function toggle() {
  const menu = buttons().find((item) => item.getAttribute('aria-label')?.startsWith('Tradução'))
  assert(menu, 'missing menu')
  await act(async () => menu.click())
  await settle()
  const element = document.querySelector<HTMLButtonElement>('[role="dialog"] [role="switch"]')
  assert(element, 'missing switch')
  await act(async () => element.click())
  await settle()
  await act(async () => menu.click())
  await settle()
}
/** Types over all of the text, as after Ctrl+A. */
async function replaceAll(value: string) {
  await act(async () => {
    field().focus()
    field().setSelectionRange(0, field().value.length)
    field().dispatchEvent(new KeyboardEvent('keydown', { key: value[0], bubbles: true }))
  })
  await type(value)
}
const sending = (language: string) => `Enviando em ${language}`

await check('off, a message is sent as it is', async () => {
  await start()
  assert(!text().includes('Enviando em') && !text().includes('Escolha o idioma'), 'language while off')
  await type('Oi')
  await enter()
  equal(to('messages/text').map((item) => item.text), ['Oi'], 'sent')
  equal([to('draft').length, originals()], [0, []], 'translation while off')
})
await check('switched on, the language comes from the received messages', async () => {
  await toggle()
  equal(settings[chat.id], { ...off, hasOriginals: true, hasTranscripts: false, translateOutgoing: true, writingLanguage: 'es-PY' }, 'settings')
  assert(button(sending('espanhol (Paraguai)')), `language: ${text()}`)
  // A button has no name when its text is a status.
  assert(!button(sending('espanhol (Paraguai)'))?.querySelector('[role]') && [...document.querySelectorAll('[role="status"]')].some((item) => item.textContent === sending('espanhol (Paraguai)')), 'names')
  assert(button('Tradução: o que você escreve'), 'menu label')
})
await check('the first Enter shows the translation, and the second one sends it', async () => {
  await type('Bom *dia*\namigo')
  assert(button('Traduzir') && !button('Enviar mensagem'), 'button before')
  await enter()
  equal(to('draft'), [{ language: 'es-PY', text: 'Bom *dia*\namigo' }], 'request')
  equal(field().value, 'es-PY: Bom *dia*\namigo', 'translation')
  equal(preview(), 'Tradução para espanhol (Paraguai). Confira e envie. Você digitou: Bom *dia* amigo', 'preview')
  assert(document.activeElement === field() && field().selectionStart === field().value.length, 'focus')
  equal(to('messages/text').length, 1, 'sent too early')
  await enter()
  equal(to('messages/text').at(-1).text, 'es-PY: Bom *dia*\namigo', 'sent')
  equal(originals(), ['Bom *dia*\namigo'], 'original')
  equal([field().value, preview(), store.get(chatDraftTranslationsAtom)], ['', null, {}], 'after sending')
  const last = [...document.querySelectorAll<HTMLElement>('[data-message-id]')].at(-1)
  assert(last?.innerText.includes('es-PY: Bom dia') && last.querySelector('[data-slot="message-original"]'), `bubble: ${last?.innerText}`)
})
await check('the originals of earlier messages are loaded once', async () => {
  await start()
  const asked = to('originals')
  equal(asked.length, 1, 'requests')
  assert(asked[0].messageIds.includes(earlier.id) && !asked[0].messageIds.includes(received.id), 'ids')
  equal(bubble(0).querySelector('[data-slot="message-original"]')?.textContent, 'TraduzidaVer o que eu digitei', 'line')
  assert(!bubble(1).querySelector('[data-slot="message-original"]'), 'line under a received message')
  assert(bubble(0).innerText.includes('Buenas'), 'sent text')
  await click('Ver o que eu digitei')
  assert(!bubble(0).innerText.includes('Buenas') && bubble(0).querySelector('strong')?.textContent === 'amigo', `typed text: ${bubble(0).innerHTML}`)
  equal(bubble(0).querySelector('[data-slot="message-original"]')?.textContent, 'O que você digitouVer tradução', 'line of the original')
  await click('Ver tradução')
  assert(bubble(0).innerText.includes('Buenas'), 'back')
  // A text of another tab, for the text that the message had before an edit.
  await act(async () => store.set(applyOriginalsAtom, [{ messageId: earlier.id, sent: 'before', text: 'antes' }]))
  await click('Ver o que eu digitei')
  assert(bubble(0).querySelector('strong')?.textContent === 'amigo', 'original of another text')
})
await check('an edited translation is sent as edited', async () => {
  await type('Até logo')
  await enter()
  await type('es-PY: Até logo!')
  assert(preview()?.includes('Até logo'), 'original')
  await enter()
  equal([to('messages/text').at(-1).text, originals()], ['es-PY: Até logo!', ['Até logo']], 'sent')
})
await check('the person goes back to what they typed', async () => {
  await type('Outra coisa')
  await enter()
  await click('Voltar ao que você digitou')
  equal([field().value, preview()], ['Outra coisa', null], 'draft')
  assert(document.activeElement === field(), 'focus')
  const before = to('draft').length
  await enter()
  equal([to('draft').length - before, field().value], [1, 'es-PY: Outra coisa'], 'translated again')
})
await check('the preview is still there after a reload and in another chat', async () => {
  await start()
  equal(field().value, 'es-PY: Outra coisa', 'draft')
  assert(preview()?.endsWith('Você digitou: Outra coisa'), `preview: ${preview()}`)
  await act(async () => store.set(selectedChatIdAtom, groupId))
  await settle()
  await settle()
  equal([field().value, preview()], ['', null], 'other chat')
  await act(async () => store.set(selectedChatIdAtom, chat.id))
  await settle()
  await act(() => wait(600))
  await enter()
  equal(to('messages/text').at(-1).text, 'es-PY: Outra coisa', 'sent')
})
await check('Enter while the translation is on its way does nothing, and neither does a key that is held down', async () => {
  const release = holding()
  const before = [to('draft').length, to('messages/text').length]
  const now = () => [to('draft').length - before[0], to('messages/text').length - before[1]]
  await type('Devagar')
  await enter({ repeat: true })
  equal(now(), [0, 0], 'held down before')
  await enter()
  assert(field().readOnly && field().getAttribute('aria-busy') === 'true', 'field while translating')
  assert(button('Traduzir')?.disabled, 'button while translating')
  await enter()
  await enter({ repeat: true })
  equal(now(), [1, 0], 'while translating')
  await release()
  await enter({ repeat: true })
  equal([now(), field().value], [[1, 0], 'es-PY: Devagar'], 'held down')
  // Two presses at once send one message.
  await act(async () => { for (let i = 0; i < 2; i++) field().dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true })) })
  await settle()
  equal(now(), [1, 1], 'pressed twice')
})
await check('a failure sends nothing and keeps the text', async () => {
  refusals['post draft'] = { status: 400, code: 'AI_NO_CREDIT' }
  const before = to('messages/text').length
  await type('Falhou')
  await enter()
  const alert = document.querySelector('[role="alert"]')?.textContent
  assert(alert?.startsWith('Não foi traduzida, e nada foi enviado.') && alert.length > 45, `reason: ${alert}`)
  refusals['post draft'] = { status: 500 }
  await enter()
  assert(document.querySelector('[role="alert"]')?.textContent?.endsWith('Tente novamente mais tarde.'), 'unknown reason')
  equal([field().value, preview(), to('messages/text').length - before], ['Falhou', null, 0], 'draft')
  delete refusals['post draft']
  await enter()
  equal([field().value, document.querySelector('[role="alert"]')], ['es-PY: Falhou', null], 'second attempt')
  // The translation stays when WhatsApp refuses the message.
  refusals['post messages'] = { status: 400, code: 'SESSION_NOT_CONNECTED' }
  await enter()
  assert(document.querySelector('[role="alert"]') && preview()?.includes('Falhou') && field().value === 'es-PY: Falhou', 'after a refused message')
  delete refusals['post messages']
  await type('')
  equal([preview(), store.get(chatDraftTranslationsAtom)], [null, {}], 'empty draft')
})
await check('a text in the right language is shown unchanged, and an edit of it is looked at again', async () => {
  draftAnswer = () => null
  await type('Hola')
  await enter()
  equal([field().value, preview()], ['Hola', 'O texto já está em espanhol (Paraguai). Envie como está.'], 'preview')
  assert(!button('Voltar ao que você digitou'), 'nothing to go back to')
  await type('Hola amigo')
  equal(preview(), null, 'preview after an edit')
  await enter()
  await enter()
  equal([to('messages/text').at(-1).text, originals().includes('Hola amigo')], ['Hola amigo', false], 'sent')
  draftAnswer = (value, language) => `${language}: ${value}`
})
await check('a text without words is sent at once', async () => {
  const before = to('draft').length
  await type('👍 https://example.com/a')
  assert(button('Enviar mensagem'), 'button')
  await enter()
  equal([to('messages/text').at(-1).text, to('draft').length], ['👍 https://example.com/a', before], 'sent')
})
await check('a translation over the limit cannot be sent until it is shorter', async () => {
  draftAnswer = () => `${'a '.repeat(2048)}a`
  const before = to('messages/text').length
  await type('Longa')
  await enter()
  assert(preview()?.includes('longa demais') && text().includes('4097/4096') && button('Enviar mensagem')?.disabled, `over the limit: ${preview()}`)
  await enter()
  equal(to('messages/text').length, before, 'sent')
  await start()
  equal(field().value.length, 4097, 'draft after a reload')
  await type('a '.repeat(2048))
  assert(!preview()?.includes('longa demais'), 'hint')
  await enter()
  equal(to('messages/text').at(-1).text.length, 4096, 'sent when shorter')
  draftAnswer = (value, language) => `${language}: ${value}`
})
await check('a quick message is a new text', async () => {
  await type('Antes')
  await enter()
  await type('/preco')
  await enter()
  equal([field().value, preview()], ['O preço é 10', null], 'draft')
  await enter()
  equal(field().value, 'es-PY: O preço é 10', 'translated')
})
await check('another language brings back what was typed, and so does switching off', async () => {
  await click('Voltar ao que você digitou')
  await click(sending('espanhol (Paraguai)'))
  equal(listed().slice(0, 2), ['Sugerir pelas mensagens recebidas', 'Espanhol (Paraguai)Idioma atual'], 'first entries')
  await pick('Francês')
  assert(document.activeElement === field() && !listed().length, 'focus')
  await enter()
  equal(field().value, 'fr: O preço é 10', 'French')
  await toggle()
  equal([field().value, preview(), settings[chat.id].translateOutgoing], ['O preço é 10', null, false], 'switched off')
  // The language is kept, and a new suggestion is a choice.
  requests = []
  await toggle()
  equal(to('suggested-language').length, 0, 'suggestion for a chosen language')
  suggested = 'de'
  await click(sending('francês'))
  await pick('Sugerir pelas mensagens recebidas')
  assert(button(sending('alemão')), `suggested: ${text()}`)
})
await check('a change during the translation throws it away', async () => {
  const release = holding()
  await enter()
  await act(async () => client.setQueryData(chatKeys.translation(mockSessionId, chat.id), { ...settings[chat.id], writingLanguage: 'it' }))
  await release()
  equal([field().value, preview(), field().readOnly], ['O preço é 10', null, false], 'draft')
})
await check('a press that comes too early to be about the translation does not send it', async () => {
  settings[chat.id] = { ...settings[chat.id], writingLanguage: 'fr' }
  await start()
  const before = to('messages/text').length
  await type('Com pressa')
  await press()
  assert(preview(), 'preview')
  for (let i = 0; i < 4; i++) { await press(); await act(() => wait(300)) }
  equal([to('messages/text').length, field().value], [before, 'fr: Com pressa'], 'sent')
  await act(() => wait(600))
  await press()
  equal(to('messages/text').at(-1).text, 'fr: Com pressa', 'after a pause')
})
await check('the translation does not take the focus from another field', async () => {
  const search = document.body.appendChild(document.createElement('input'))
  await type('Devagar')
  const release = holding()
  await press()
  await act(async () => search.focus())
  await release()
  equal([field().value, document.activeElement === search], ['fr: Devagar', true], 'after the translation')
  await act(async () => field().focus())
  await click('Voltar ao que você digitou')
  assert(document.activeElement === field(), 'after going back')
  await click(sending('francês'))
  assert(listed().length, 'picker')
  await act(async () => { search.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, button: 0, pointerType: 'mouse' })); search.click(); search.focus() })
  await settle()
  equal([listed().length, document.activeElement === search], [0, true], 'after a click outside the picker')
  search.remove()
})
await check('a slow translation can be cancelled', async () => {
  const release = holding('draft')
  await type('Demora')
  await press()
  button('Cancelar')?.focus()
  await click('Cancelar')
  equal([field().readOnly, field().value, preview(), document.activeElement === field(), !!button('Cancelar')], [false, 'Demora', null, true, false], 'cancelled')
  assert(!document.querySelector('[role="alert"]'), 'error')
  assert(aborted, 'request that goes on')
  await type('Demora muito')
  await press()
  assert(field().readOnly, 'second request')
  await toggle()
  equal([field().readOnly, field().value], [false, 'Demora muito'], 'switched off')
  await release()
  await toggle()
  equal([field().value, preview()], ['Demora muito', null], 'late answer')
  // Another change of the draft, which only another part of the page can make.
  const second = holding()
  await press()
  await act(async () => store.set(chatDraftsAtom, (all) => ({ ...all, [draftKey]: 'Outro' })))
  await second()
  equal([field().value, preview()], ['Outro', null], 'changed draft')
})
await check('a text with little of the translation left is translated again', async () => {
  await type('O seu pedido saiu')
  await enter()
  const before = to('messages/text').length
  for (const value of ['O', 'Outra coisa, por favor', 'fr: O seu pedido saiu, e mais uma frase bem comprida que ninguém traduziu ainda, para o cliente']) {
    await type(value)
    equal([preview(), !!button('Traduzir')], [null, true], value)
  }
  // An edit is an edit, also after other ones that went too far.
  await type('fr: O seu pedido saiu ontem')
  assert(preview()?.endsWith('Você digitou: O seu pedido saiu'), 'preview after an edit')
  await type('Outra coisa')
  await enter()
  equal([to('messages/text').length, field().value], [before, 'fr: Outra coisa'], 'draft')
  await type('')
})
await check('text right behind a link is text', async () => {
  const before = [to('draft').length, to('messages/text').length]
  for (const value of ['https://example.com请看这个', 'https://example.com"hola"']) {
    await type(value)
    await enter()
    equal(to('draft').at(-1).text, value, 'request')
    await type('')
  }
  equal([to('draft').length, to('messages/text').length], [before[0] + 2, before[1]], 'sent')
})
await check('nothing is sent while the switch is being stored', async () => {
  await toggle()
  equal(settings[chat.id].translateOutgoing, false, 'off')
  const release = holding('settings')
  await toggle()
  const before = to('messages/text').length
  await type('Logo')
  assert(button('Enviar mensagem')?.disabled, 'button')
  await press()
  equal(to('messages/text').length, before, 'sent')
  await release()
  await enter()
  equal(field().value, 'fr: Logo', 'translated')
})
await check('a suggestion does not replace a choice or a translation', async () => {
  await click('Voltar ao que você digitou')
  suggested = 'de'
  const asked = to('suggested-language').length
  const suggest = async () => { await click(sending('francês')); await pick('Sugerir pelas mensagens recebidas') }
  const release = holding('suggested-language')
  await suggest()
  await click('Procurando o idioma…')
  await pick('Sugerir pelas mensagens recebidas')
  equal(to('suggested-language').length, asked + 1, 'two at once')
  await enter()
  await type('fr: Logo mais')
  await release()
  equal([field().value, settings[chat.id].writingLanguage], ['fr: Logo mais', 'fr'], 'edited translation')
  await click('Voltar ao que você digitou')
  const second = holding('suggested-language')
  await suggest()
  await click('Procurando o idioma…')
  await pick('Italiano')
  await second()
  equal(settings[chat.id].writingLanguage, 'it', 'choice')
  // The choice is still being stored when the suggestion arrives.
  await act(async () => client.setQueryData(chatKeys.translation(mockSessionId, chat.id), settings[chat.id] = { ...settings[chat.id], writingLanguage: 'fr' }))
  const third = holding('suggested-language')
  await suggest()
  const stored = holding('settings')
  await click('Procurando o idioma…')
  await pick('Italiano')
  await third()
  await settle()
  await stored()
  equal(settings[chat.id].writingLanguage, 'it', 'choice that was being stored')
})
await check('a change in another tab brings back what was typed, and only in that chat', async () => {
  await enter()
  const other = { original: 'x', language: 'it', text: 'y', same: false }
  await act(async () => {
    store.set(chatDraftsAtom, (all) => ({ ...all, other: 'y' }))
    store.set(chatDraftTranslationsAtom, (all) => ({ ...all, other }))
  })
  assert(field().value.startsWith('it: '), 'translation')
  // While the message is being sent, its text stays.
  const release = holding('messages/text')
  await press()
  await act(async () => client.setQueryData(chatKeys.translation(mockSessionId, chat.id), { ...settings[chat.id], translateOutgoing: false }))
  await settle()
  assert(field().value.startsWith('it: '), 'text while sending')
  await act(async () => client.setQueryData(chatKeys.translation(mockSessionId, chat.id), settings[chat.id]))
  await release()
  equal(field().value, '', 'after sending')
  await type('Logo')
  await enter()
  settings[chat.id] = { ...settings[chat.id], writingLanguage: 'fr' }
  await act(async () => client.setQueryData(chatKeys.translation(mockSessionId, chat.id), settings[chat.id]))
  await settle()
  equal([field().value, preview(), store.get(chatDraftTranslationsAtom)], ['Logo', null, { other }], 'draft')
  await act(async () => store.set(chatDraftsAtom, {}))
  // What is left of a translation without its draft belongs to nothing.
  await act(async () => store.set(chatDraftTranslationsAtom, { [draftKey]: { ...other, language: 'fr' } }))
  equal(preview(), null, 'translation without a draft')
  await act(async () => store.set(chatDraftTranslationsAtom, {}))
})
await check('a message that is confirmed late gets what was typed', async () => {
  await type('Tarde')
  await enter()
  const before = originals().length
  refusals['post messages'] = { status: 504 }
  await enter()
  equal([originals().length, !!document.querySelector('[role="alert"]')], [before, true], 'unconfirmed')
  delete refusals['post messages']
  const { clientRequestId } = to('messages/text').at(-1)
  const late = mockMessage(890, chat.id, { fromMe: true, status: 'sent', text: 'fr: Tarde', clientRequestId, orderAt: '2026-10-31T14:00:00.000Z' })
  messages.push(late)
  await act(async () => store.set(applyChatMessagesAtom, [late]))
  await settle()
  await act(async () => store.set(applyChatMessagesAtom, [mockMessage(891, chat.id, { orderAt: '2026-10-31T14:00:01.000Z' })]))
  await settle()
  equal(originals().slice(before), ['Tarde'], 'stored')
  await act(async () => store.set(chatDraftsAtom, {}))
})
await check('a message that arrives before its send fails gets what was typed', async () => {
  await type('Cedo')
  await enter()
  const before = originals().length
  refusals['post messages'] = { status: 504 }
  const release = holding('messages/text')
  await press()
  const { clientRequestId } = to('messages/text').at(-1)
  const early = mockMessage(892, chat.id, { fromMe: true, status: 'sent', text: 'fr: Cedo', clientRequestId, orderAt: '2026-10-31T14:00:02.000Z' })
  messages.push(early)
  await act(async () => store.set(applyChatMessagesAtom, [early]))
  await release()
  delete refusals['post messages']
  equal([originals().slice(before), field().value], [['Cedo'], ''], 'stored')
})
await check('the originals of new messages are asked for together, and again after a failure', async () => {
  const at = (id: number, changes = {}) => mockMessage(id, chat.id, { fromMe: true, status: 'sent', text: `n${id}`, orderAt: `2026-10-31T15:00:00.${id}Z`, ...changes })
  const arrive = (...items: MessageDTO[]) => act(async () => store.set(applyChatMessagesAtom, items))
  await act(() => wait(1200))
  requests = []
  const others = [at(901, { fromMe: false }), at(902, { deletedAt: '2026-10-31T15:00:00.000Z' }), at(903, { type: 'image' })]
  await arrive(at(900), ...others)
  await settle()
  await arrive(at(904))
  equal(to('originals').length, 0, 'at once')
  await act(() => wait(1200))
  equal(to('originals').map((item) => item.messageIds), [[at(900).id, at(904).id]], 'together')
  refusals['post originals'] = { status: 500 }
  await arrive(at(905))
  await act(() => wait(1200))
  delete refusals['post originals']
  await arrive(at(907))
  await act(() => wait(1200))
  // One that another tab stored meanwhile stays.
  await act(async () => store.set(applyOriginalsAtom, [{ messageId: at(908).id, sent: 'n908', text: 'typed' }]))
  await act(() => wait(10_000))
  await arrive(at(906), at(908))
  await act(() => wait(1200))
  equal(to('originals').slice(1).map((item) => item.messageIds), [[at(905).id], [at(907).id], [at(905).id, at(906).id]], 'after a failure')
  // The server takes 100 at most.
  await arrive(...Array.from({ length: 101 }, (_, index) => mockMessage(2000 + index, chat.id, { fromMe: true, status: 'sent', text: `m${index}`, orderAt: '2026-10-31T16:00:00.000Z' })))
  await act(() => wait(1200))
  equal(to('originals').slice(4).map((item) => item.messageIds.length), [100, 1], 'many')
})
await check('without a language, the person picks one before the first translation', async () => {
  settings[chat.id] = off
  suggested = null
  await start()
  await toggle()
  await type('Escolha')
  assert(text().includes('As mensagens recebidas não mostram um idioma. Escolha um.') && button('Escolha o idioma de envio'), `no suggestion: ${text()}`)
  await enter()
  assert(listed().includes('Espanhol') && !to('draft').length, 'picker')
  // The key is still down, or pressed twice.
  const picker = document.activeElement
  assert(picker instanceof HTMLInputElement, 'focus of the picker')
  await press({ repeat: true }, picker)
  await press({}, picker)
  await act(() => wait(600))
  await press({ repeat: true }, picker)
  assert(listed().length && settings[chat.id].writingLanguage === null, 'first language')
  await pick('Espanhol')
  equal([to('draft').length, field().value], [0, 'Escolha'], 'after the choice')
  await enter()
  equal(field().value, 'es: Escolha', 'translated')
  await click('Voltar ao que você digitou')
  refusals['post suggested-language'] = { status: 401, code: 'AI_KEY_REFUSED' }
  await click(sending('espanhol'))
  await pick('Sugerir pelas mensagens recebidas')
  assert(text().includes('Não foi possível sugerir um idioma') && button(sending('espanhol')), 'failed suggestion')
  refusals['patch settings'] = { status: 500 }
  await click(sending('espanhol'))
  await pick('Francês')
  assert(button(sending('espanhol')), 'language that was not stored')
  delete refusals['patch settings']
  await act(async () => store.set(chatDraftsAtom, {}))
})
await check('in a group, the person picks the language, and mentions stay mentions', async () => {
  await start(groupId)
  await toggle()
  equal(to('suggested-language').length, 0, 'suggestion in a group')
  await click('Escolha o idioma de envio')
  assert(!listed().includes('Sugerir pelas mensagens recebidas'), 'suggestion in the list')
  await pick('Inglês')
  await type('Oi @ana')
  await enter()
  equal(field().value, 'Oi @Ana Paula ', 'chosen member')
  draftAnswer = () => 'Hi @100100さん'
  await enter()
  equal(to('draft'), [{ language: 'en', text: 'Oi @100100 ' }], 'request without the name')
  equal(field().value, 'Hi @Ana Paula さん', 'translation with the name')
  await click('Voltar ao que você digitou')
  await enter()
  await enter()
  const message = to('messages/text').at(-1)
  equal([message.text, message.mentions, originals()], ['Hi @100100 さん', ['100100@lid'], ['Oi @Ana Paula ']], 'sent')
})
await check('a message whose original cannot be stored is sent', async () => {
  refusals['put originals'] = { status: 500 }
  await type('Oi')
  await enter()
  await enter()
  equal(field().value, '', 'draft')
  assert(text().includes('não foi possível guardar o que você digitou') && button('Ver o que eu digitei'), 'notice')
  delete refusals['put originals']
})
await check('a signature is not translated, and the original belongs to the signed message', async () => {
  signature = '*Ana:*\n'
  await type('Assinada')
  await enter()
  equal(to('draft').at(-1).text, 'Assinada', 'draft')
  await enter()
  signature = ''
  const last = [...document.querySelectorAll<HTMLElement>('[data-message-id]')].at(-1)
  assert(last?.innerText.includes('Ana:'), `signed: ${last?.innerText}`)
  equal([originals().at(-1), last.querySelector('[data-slot="message-original"]')?.textContent], ['Assinada', 'TraduzidaVer o que eu digitei'], 'original')
})
await check('nothing is sent before the settings are known', async () => {
  refusals['get settings'] = { status: 503 }
  await start(groupId)
  const before = to('messages/text').length
  await type('Oi')
  await enter()
  equal([to('messages/text').length, button('Enviar mensagem')?.disabled], [before, true], 'while they are loaded')
  // The first attempts are repeated without a word.
  for (let i = 0; i < 100 && !text().includes('ainda não sabe'); i++) await settle()
  await enter()
  assert(text().includes('O Zappaz ainda não sabe se deve traduzir esta conversa') && button('Enviar mensagem')?.disabled, `notice: ${text()}`)
  equal(to('messages/text').length, before, 'sent')
  // Neither is anything while the browser is offline, or with an answer that is no settings.
  delete refusals['get settings']
  await start()
  onlineManager.setOnline(false)
  await act(async () => store.set(selectedChatIdAtom, groupId))
  await settle()
  await type('Oi')
  await enter()
  onlineManager.setOnline(true)
  await settle()
  htmlSettings = true
  await start(groupId)
  await settle()
  await enter()
  assert(text().includes('ainda não sabe'), 'notice after a wrong answer')
  equal(to('messages/text').length, 0, 'sent with unknown settings')
  // They are read again without a click.
  htmlSettings = false
  await act(() => wait(11_000))
  assert(button(sending('inglês')), `settings again: ${text()}`)
  // The web app keeps working when there is nothing to load, as for a chat that is gone.
  refusals['get settings'] = { status: 404, code: 'CONVERSATION_NOT_FOUND' }
  await start(groupId)
  await enter()
  equal(to('messages/text').at(-1)?.text, 'Oi', 'sent without settings')
  const reads = to('settings').length
  await act(() => wait(11_000))
  equal(to('settings').length, reads, 'reads of settings that are not there')
  // A person can go on without them, here before there is any answer.
  delete refusals['get settings']
  settingsHeld = new Promise(() => {})
  await start(groupId)
  await type('Urgente')
  assert(!text().includes('ainda não sabe') && button('Enviar mensagem')?.disabled, 'at first')
  await act(() => wait(2100))
  await click('Enviar sem traduzir')
  assert(!text().includes('ainda não sabe'), 'notice')
  await enter()
  equal(to('messages/text').at(-1)?.text, 'Urgente', 'sent on purpose')
  settingsHeld = undefined
  delete refusals['get settings']
})
await act(async () => root?.unmount())
document.body.textContent = JSON.stringify(results)
