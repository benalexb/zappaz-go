import '../support/pt-br'
import { QueryClient } from '@tanstack/react-query'
import { createStore, Provider, useAtomValue } from 'jotai'
import { queryClientAtom } from 'jotai-tanstack-query'
import { act } from 'react'
import { createRoot } from 'react-dom/client'
import { MemoryRouter } from 'react-router'
import { aiConnectionKeys } from '../../src/atoms/ai-connections'
import {
  apiChatConversationsAtom,
  applyChatMessagesAtom,
  chatSessionStateAtom,
  chatSubscribedAtom,
  chatSubscribedSessionIdAtom,
  selectedChatAtom,
} from '../../src/atoms/chat-cache'
import { chatTranslationEffectAtom } from '../../src/atoms/chat-translation'
import { mediaKeys } from '../../src/atoms/media'
import { quickMessageKeys } from '../../src/atoms/quick-messages'
import { chatSessionIdAtom, selectedChatIdAtom } from '../../src/atoms/ui'
import ConversationList from '../../src/components/chat/conversation-list'
import ConversationPanel from '../../src/components/chat/conversation-panel'
import { api } from '../../src/lib/api-client'
import type { AiConnection } from '../../src/lib/ai-connections'
import type { TranslationSettings } from '../../src/lib/chat/translation'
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
let copied = ''
Object.defineProperty(navigator, 'clipboard', { value: { writeText: async (text: string) => { copied = text } } })

const [chat] = mockConversations
const at = (value: number, text: string | null, more = {}) => mockMessage(value, chat.id, { text, orderAt: `2026-10-31T12:${String(value - 600).padStart(2, '0')}:00.000Z`, ...more })
const old = Array.from({ length: 19 }, (_, index) => at(601 + index, `old ${index}`))
const special = at(630, 'Hola @5511900000001, *mira* https://example.com/a', { mentions: ['5511900000001@s.whatsapp.net'] })
const sent = at(631, 'Já vou ver', { fromMe: true, status: 'read' })
const same = at(632, 'Tudo certo')
const failing = at(633, 'Hasta luego')
const messages = [...old, special, sent, same, failing]
const list = { ...chat, lastMessage: failing, messages: [] }
let settings: TranslationSettings = { translateIncoming: false, readingLanguage: null, translateOutgoing: false, writingLanguage: null, hasOriginals: false, hasTranscripts: false }
const changes: unknown[] = []
const asks: { language: string; messageIds: string[] }[] = []
let hold: Promise<void> | undefined
let failures: Record<string, string> = { [failing.id]: 'AI_RATE_LIMITED' }
const translations: Record<string, string | null> = { [special.id]: 'Olá @5511900000001, *veja* https://example.com/a', [same.id]: null }
api.defaults.adapter = async (config) => {
  const url = config.url ?? ''
  const reply = (data: unknown, more = {}) => ({ data: { status: 'success', data, ...more }, status: 200, statusText: 'OK', headers: {}, config })
  const page = { page: { nextCursor: null, hasMore: false } }
  if (url.endsWith('/settings')) {
    if (config.method === 'patch') { changes.push(JSON.parse(config.data)); settings = { ...settings, ...JSON.parse(config.data) } }
    return reply(settings)
  }
  if (url.endsWith('/translations')) {
    const ask = JSON.parse(config.data) as (typeof asks)[number]
    asks.push(ask)
    await hold
    const known = store.get(selectedChatAtom)?.messages ?? []
    return reply({
      translations: ask.messageIds.filter((id) => !failures[id]).map((messageId) => {
        const source = known.find((item) => item.id === messageId)?.text ?? ''
        return { messageId, source, text: messageId in translations ? translations[messageId] : `${source} (${ask.language})` }
      }),
      failures: ask.messageIds.filter((id) => failures[id]).map((messageId) => ({ messageId, code: failures[messageId] })),
    })
  }
  if (url.endsWith('/messages')) return reply(messages, { ...page, boundaries: { first: null, last: null } })
  if (url.endsWith('/conversations')) return reply([list], page)
  if (url.includes('/conversations/')) return reply(list)
  return reply([])
}

const connection: AiConnection = { id: 'a1', provider: 'openai', baseUrl: null, keyHint: '1234', model: 'gpt-6-luna', translates: false, transcriptionModel: 'gpt-transcribe', transcribes: false, needsKey: false }
const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } })
client.setQueryData(quickMessageKeys.list(mockSessionId), [])
client.setQueryData(mediaKeys.limits, { maxFileSizeMb: 10, maxFileSizeBytes: 10 * 1024 * 1024 })
const connections = (value: AiConnection[]) => act(async () => { client.setQueryData(aiConnectionKeys.all, value) })
client.setQueryData(aiConnectionKeys.all, [])
const store = createStore()
store.set(queryClientAtom, client)
store.set(chatSessionIdAtom, mockSessionId)
store.set(chatSubscribedSessionIdAtom, mockSessionId)
store.set(chatSubscribedAtom, true)
store.set(chatSessionStateAtom, { connected: true, enabled: true, syncStatus: 'idle' })
store.set(selectedChatIdAtom, chat.id)

function Page() {
  useAtomValue(chatTranslationEffectAtom)
  const conversation = useAtomValue(selectedChatAtom)
  return (
    <>
      <ConversationList conversations={useAtomValue(apiChatConversationsAtom)} selectedId={chat.id} onSelect={() => {}} />
      <ConversationPanel conversation={conversation} onBack={() => {}} onSend={() => true} />
    </>
  )
}
const root = createRoot(document.body.appendChild(document.createElement('div')))
const settle = () => act(async () => { await new Promise((resolve) => setTimeout(resolve, 40)) })
await act(async () => root.render(<MemoryRouter><Provider store={store}><Page /></Provider></MemoryRouter>))
await settle()
await settle()

const bubble = (message: { id: string }) => { const element = document.querySelector<HTMLElement>(`[data-message-id="${message.id}"]`); assert(element, 'missing message'); return element }
const line = (message: { id: string }) => bubble(message).querySelector('[data-slot="message-translation"]')?.textContent ?? null
const menu = () => { const element = document.querySelector<HTMLElement>('[role="dialog"]'); assert(element, 'missing menu'); return element }
const items = () => [...menu().querySelectorAll<HTMLElement>('[cmdk-item]')]
async function click(name: string, root: ParentNode = document) {
  const element = [...root.querySelectorAll<HTMLElement>('button')].find((item) => item.getAttribute('aria-label') === name || item.textContent === name)
  assert(element, `missing button ${name}`)
  await act(async () => element.click())
  await settle()
}
async function pick(name: string) {
  const element = items().find((item) => item.textContent === name)
  assert(element, `missing language ${name}: ${items().map((item) => item.textContent)}`)
  await act(async () => element.click())
  await settle()
}
async function search(value: string) {
  const input = menu().querySelector('input')
  assert(input, 'missing search')
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')?.set?.call(input, value)
    input.dispatchEvent(new Event('input', { bubbles: true }))
  })
  await settle()
}
const toggle = () => { const element = [...menu().querySelectorAll<HTMLButtonElement>('[role="switch"]')][1]; assert(element, 'missing switch'); return element }

await check('without a provider the menu leads to the account page', async () => {
  assert(!asks.length && line(special) === null, 'translated while off')
  await click('Tradução')
  assert(toggle().disabled, 'switch works without a provider')
  equal(menu().querySelector('a')?.getAttribute('href'), '/account', 'link')
  // A provider that is not chosen for translation is not enough.
  await connections([connection])
  assert(toggle().disabled && menu().querySelector('a'), 'provider that does not translate')
})
await check('switched on, the bubbles keep the original until the translation is there', async () => {
  await connections([{ ...connection, translates: true }])
  assert(!toggle().disabled && !menu().querySelector('a'), 'switch is off limits')
  let release = () => {}
  hold = new Promise((resolve) => { release = resolve })
  await act(async () => toggle().click())
  await settle()
  equal(changes, [{ translateIncoming: true }], 'changes')
  equal(line(special), 'Traduzindo…', 'line')
  assert(bubble(special).textContent?.includes('Hola'), 'original hidden while it is translated')
  release()
  hold = undefined
  await settle()
  equal(line(special), 'TraduzidaVer original', 'line')
  assert(document.querySelector('button[aria-label="Tradução: mensagens recebidas em português (Brasil)"]'), 'menu does not say that it is on')
})
await check('mentions, formatting and links work in a translation', async () => {
  const content = bubble(special)
  equal(content.querySelector('[data-slot="mention"]')?.textContent?.startsWith('@'), true, 'mention')
  equal(content.querySelector('strong')?.textContent, 'veja', 'bold')
  equal(content.querySelector('strong')?.closest('p')?.dir, 'auto', 'Arabic and Hebrew need their own direction')
  equal(content.querySelector('a')?.getAttribute('href'), 'https://example.com/a', 'link')
  assert(!content.textContent?.includes('Hola'), 'both texts are shown')
})
await check('one click shows the original, and another one the translation', async () => {
  await click('Ver original', bubble(special))
  assert(bubble(special).textContent?.includes('Hola'), 'original')
  equal(line(special), 'Ver tradução', 'line')
  await click('Ver tradução', bubble(special))
  assert(bubble(special).textContent?.includes('Olá'), 'translation')
})
await check('copy takes the text that is shown', async () => {
  const copy = async () => {
    const trigger = bubble(old[18]).querySelector('[data-slot="dropdown-menu-trigger"]')
    assert(trigger, 'missing actions')
    await act(async () => { trigger.dispatchEvent(new PointerEvent('pointerdown', { button: 0, pointerType: 'mouse', bubbles: true })) })
    await settle()
    const item = document.querySelector('[role="menuitem"] .lucide-copy')?.closest<HTMLElement>('[role="menuitem"]')
    assert(item, 'missing copy')
    await act(async () => item.click())
    await settle()
  }
  await copy()
  equal(copied, 'old 18 (pt-BR)', 'translation')
  await click('Ver original', bubble(old[18]))
  await copy()
  equal(copied, 'old 18', 'original')
})
await check('sent messages, and those in the language of the person, have no mark', async () => {
  equal([line(sent), line(same)], [null, null], 'lines')
  assert(bubble(same).textContent?.includes('Tudo certo'), 'missing text')
})
await check('the conversation list keeps the original', async () => {
  await act(async () => store.set(applyChatMessagesAtom, [{ ...failing, revision: 2 }]))
  failures = {}
  await click('Tentar novamente', bubble(failing))
  assert(bubble(failing).textContent?.includes('Hasta luego (pt-BR)'), 'retry')
  const row = [...document.querySelectorAll('button')].find((item) => item.textContent?.includes('Hasta luego') && !item.closest('[data-message-id]'))
  assert(row && !row.textContent?.includes('(pt-BR)'), 'list')
})
await check('a failed message keeps the original and offers to try again', async () => {
  const next = at(634, 'Buenas noches')
  const long = at(635, 'Un texto muy largo')
  failures = { [next.id]: 'AI_RATE_LIMITED', [long.id]: 'AI_TEXT_TOO_LONG' }
  await act(async () => store.set(applyChatMessagesAtom, [next, long]))
  await settle()
  equal(line(next), 'Não traduzidaTentar novamente', 'failed')
  assert(bubble(next).textContent?.includes('Buenas noches'), 'original')
  equal([line(long), bubble(long).querySelectorAll('[data-slot="message-translation"] button').length], ['Longa demais para traduzir', 0], 'too long')
  const before = asks.length
  failures = {}
  await click('Tentar novamente', bubble(next))
  equal(asks.slice(before).map((ask) => ask.messageIds), [[next.id]], 'requests')
  equal(line(next), 'TraduzidaVer original', 'retried')
  assert(document.activeElement === bubble(next).querySelector('[data-slot="message-translation"]'), 'focus lost after a retry')
})
await check('earlier messages are translated on a click', async () => {
  // 22 received messages were there at the start, and the latest 20 are translated.
  equal([line(old[1]), line(old[2])], [null, 'TraduzidaVer original'], 'before')
  const button = [...document.querySelectorAll('button')].find((item) => item.textContent === 'Traduzir mensagens anteriores')
  assert(button, 'missing button')
  assert(button.compareDocumentPosition(bubble(old[2])) & Node.DOCUMENT_POSITION_FOLLOWING, 'button after the first translation')
  assert(button.compareDocumentPosition(bubble(old[1])) & Node.DOCUMENT_POSITION_PRECEDING, 'button before the earlier message')
  await click('Traduzir mensagens anteriores')
  equal(line(old[0]), 'TraduzidaVer original', 'after')
  assert(document.activeElement?.getAttribute('aria-label')?.startsWith('Histórico'), 'focus lost after the click')
  assert(![...document.querySelectorAll('button')].some((item) => item.textContent === 'Traduzir mensagens anteriores'), 'button left with nothing to translate')
})
await check('a language of the list is found by its name in both languages', async () => {
  // The menus of the messages closed this one.
  await click('Tradução: mensagens recebidas em português (Brasil)')
  await search('nihon')
  equal(items().map((item) => item.textContent), ['Usar “nihon”'], 'unknown word')
  for (const [query, name] of [['japones', 'Japonês'], ['日本', 'Japonês'], ['deutsch', 'Alemão']]) {
    await search(query)
    equal(items()[0]?.textContent, name, query)
  }
  await search('japonês')
  equal(items().map((item) => item.textContent), ['Japonês'], 'the exact name offers no words of the person')
  await pick('Japonês')
  equal(changes.at(-1), { readingLanguage: 'ja' }, 'change')
  assert(bubble(special) && bubble(old[3]).textContent?.includes('old 3 (ja)'), 'translation')
  equal(items().filter((item) => item.getAttribute('aria-current')).map((item) => item.textContent), ['JaponêsIdioma atual'], 'current')
})
await check('a person describes a language in their own words, and goes back to the interface', async () => {
  equal(menu().querySelector('input')?.maxLength, 100, 'limit')
  await search('  espanhol paraguaio ')
  await pick('Usar “espanhol paraguaio”')
  equal(changes.at(-1), { readingLanguage: 'espanhol paraguaio' }, 'change')
  equal(items().slice(0, 2).map((item) => item.textContent), ['Idioma da interface (Português (Brasil))', 'espanhol paraguaioIdioma atual'], 'list')
  assert(document.querySelector('button[aria-label="Tradução: mensagens recebidas em espanhol paraguaio"]'), 'menu')
  await pick('Idioma da interface (Português (Brasil))')
  equal(changes.at(-1), { readingLanguage: null }, 'interface')
})
await check('off is possible without a provider, and brings the originals back', async () => {
  await connections([])
  assert(!toggle().disabled, 'cannot be switched off')
  const before = asks.length
  await act(async () => toggle().click())
  await settle()
  equal([changes.at(-1), line(special), asks.length], [{ translateIncoming: false }, null, before], 'off')
  assert(bubble(special).textContent?.includes('Hola'), 'original')
})
await act(async () => root.unmount())
client.clear()
document.body.textContent = JSON.stringify(results)
