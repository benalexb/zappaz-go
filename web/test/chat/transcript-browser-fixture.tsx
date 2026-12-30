import '../support/pt-br'
import { QueryClient } from '@tanstack/react-query'
import { AxiosError } from 'axios'
import { createStore, Provider, useAtomValue } from 'jotai'
import { queryClientAtom } from 'jotai-tanstack-query'
import { act } from 'react'
import { createRoot } from 'react-dom/client'
import { MemoryRouter } from 'react-router'
import { aiConnectionKeys } from '../../src/atoms/ai-connections'
import {
  applyChatMessagesAtom,
  chatSessionStateAtom,
  chatSubscribedAtom,
  chatSubscribedSessionIdAtom,
  selectedChatAtom,
} from '../../src/atoms/chat-cache'
import { chatTranscriptsEffectAtom } from '../../src/atoms/chat-stored'
import { applyTranscriptsAtom, chatTranscriptsAtom, spokenMessageAtom, transcriptsLoadingAtom } from '../../src/atoms/chat-transcripts'
import { chatEarlierTranslationAtom, chatTranslationEffectAtom, chatTranslationsAtom, translateEarlierAtom, updateChatTranslationSettingsAtom } from '../../src/atoms/chat-translation'
import { mediaKeys } from '../../src/atoms/media'
import { quickMessageKeys } from '../../src/atoms/quick-messages'
import { chatSessionIdAtom, selectedChatIdAtom } from '../../src/atoms/ui'
import ConversationPanel from '../../src/components/chat/conversation-panel'
import { useChatTranslationEffects } from '../../src/hooks/use-chat-translation-effects'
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
const recording = chat.messages.find((item) => item.type === 'audio')!.media!
type Message = ReturnType<typeof mockMessage>
const at = (value: number, more = {}) => mockMessage(value, chat.id, { orderAt: new Date(Date.UTC(2026, 9, 31, 12, 0, value - 600)).toISOString(), ...more })
const voice = (value: number, more = {}) => {
  const message = at(value, { type: 'audio', text: null, ...more })
  return { ...message, media: { ...recording, id: message.id, messageRecordId: message.id } } as Message
}
const stored = voice(601)
const old = voice(602)
const received = Array.from({ length: 20 }, (_, index) => at(603 + index, { text: `hola ${index}` }))
const first = voice(630)
const sent = voice(631, { fromMe: true, status: 'read' })
const silent = voice(632)
const failing = voice(633)
const late = voice(634)
const deleted = at(635, { type: 'audio', text: null, deletedAt: '2026-10-31T12:00:00.000Z' })
const image = at(636, { type: 'image', text: 'una foto' })
const messages = [stored, old, ...received, first, sent, silent, failing, late, deleted, image]

let settings: TranslationSettings = { translateIncoming: false, readingLanguage: null, translateOutgoing: false, writingLanguage: null, hasOriginals: false, hasTranscripts: true }
let storedTexts: Record<string, string> = { [stored.id]: 'lo de ayer' }
const loads: string[][] = []
let failLoads = false
const asks: { messageId: string; answer: (text: string) => void; refuse: (code: string | null) => void }[] = []
const translated: string[][] = []
api.defaults.adapter = async (config) => {
  const url = config.url ?? ''
  const reply = (data: unknown, more = {}) => ({ data: { status: 'success', data, ...more }, status: 200, statusText: 'OK', headers: {}, config })
  const page = { page: { nextCursor: null, hasMore: false } }
  if (url.endsWith('/settings')) {
    if (config.method === 'patch') settings = { ...settings, ...JSON.parse(config.data) }
    return reply(settings)
  }
  if (url.endsWith('/transcripts')) {
    const { messageIds } = JSON.parse(config.data) as { messageIds: string[] }
    loads.push(messageIds)
    await new Promise((resolve) => setTimeout(resolve, 10))
    if (failLoads) throw new AxiosError('offline', 'ERR_NETWORK', config)
    return reply(messageIds.filter((id) => id in storedTexts).map((messageId) => ({ messageId, text: storedTexts[messageId] })))
  }
  if (url.includes('/transcripts/')) {
    const messageId = url.split('/').at(-1)!
    return new Promise((resolve, reject) => {
      asks.push({
        messageId,
        answer: (text) => resolve(reply({ messageId, text })),
        refuse: (code) => reject(code === null
          ? new AxiosError('offline', 'ERR_NETWORK', config)
          : new AxiosError('refused', undefined, config, null, { config, data: { error: { code, message: 'technical text' } }, status: 400, statusText: '', headers: {} })),
      })
    })
  }
  if (url.endsWith('/translations')) {
    const ask = JSON.parse(config.data) as { language: string; messageIds: string[] }
    translated.push(ask.messageIds)
    return reply({
      translations: ask.messageIds.map((messageId) => {
        const entry = store.get(chatTranscriptsAtom)[messageId]
        const source = entry?.state === 'done' ? entry.text : (storedTexts[messageId] ?? messages.find((item) => item.id === messageId)?.text ?? '')
        return { messageId, source, text: `${source} (${ask.language})` }
      }),
      failures: [],
    })
  }
  if (url.endsWith('/messages')) return reply(messages.toReversed(), { ...page, boundaries: { first: null, last: null } })
  if (url.endsWith('/conversations')) return reply([{ ...chat, messages: [] }], page)
  if (url.includes('/conversations/')) return reply({ ...chat, messages: [] })
  return reply([])
}

const connection: AiConnection = { id: 'a1', provider: 'openai', baseUrl: null, keyHint: '1234', model: 'gpt-6-luna', translates: true, transcriptionModel: 'gpt-transcribe', transcribes: true, needsKey: false }
/** The state of a page that has just been loaded. */
function newStore() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } })
  client.setQueryData(quickMessageKeys.list(mockSessionId), [])
  client.setQueryData(mediaKeys.limits, { maxFileSizeMb: 10, maxFileSizeBytes: 10 * 1024 * 1024 })
  client.setQueryData(aiConnectionKeys.all, [connection])
  const store = createStore()
  store.set(queryClientAtom, client)
  store.set(chatSessionIdAtom, mockSessionId)
  store.set(chatSubscribedSessionIdAtom, mockSessionId)
  store.set(chatSubscribedAtom, true)
  store.set(chatSessionStateAtom, { connected: true, enabled: true, syncStatus: 'idle' })
  store.set(selectedChatIdAtom, chat.id)
  return store
}
const store = newStore()

function Page() {
  useChatTranslationEffects()
  return <ConversationPanel conversation={useAtomValue(selectedChatAtom)} onBack={() => {}} onSend={() => true} />
}
const root = createRoot(document.body.appendChild(document.createElement('div')))
const settle = () => act(async () => { await new Promise((resolve) => setTimeout(resolve, 40)) })
await act(async () => root.render(<MemoryRouter><Provider store={store}><Page /></Provider></MemoryRouter>))
await settle()
await settle()

const bubble = (message: { id: string }) => { const element = document.querySelector<HTMLElement>(`[data-message-id="${message.id}"]`); assert(element, 'missing message'); return element }
const box = (message: { id: string }) => bubble(message).querySelector<HTMLElement>('[data-slot="message-transcript"]')
/** What a person sees, without the words for a screen reader. */
const shown = (message: { id: string }) => {
  const copy = box(message)?.cloneNode(true) as HTMLElement | undefined
  for (const hidden of copy?.querySelectorAll('.sr-only') ?? []) hidden.remove()
  return copy?.textContent?.trim() ?? null
}
const spoken = (message: { id: string }) => box(message)?.querySelector('[role="status"]')?.textContent
const line = (message: { id: string }) => bubble(message).querySelector('[data-slot="message-translation"]')?.textContent ?? null
async function click(name: string, message: { id: string }) {
  // The player has a button with the same name.
  const element = [...bubble(message).querySelectorAll<HTMLElement>('[data-slot="message-transcript"] button, [data-slot="message-translation"] button')].find((item) => item.textContent === name)
  assert(element, `missing button ${name}`)
  await act(async () => { element.focus(); element.click() })
  await settle()
}
const askOf = (message: { id: string }) => { const ask = asks.findLast((item) => item.messageId === message.id); assert(ask, 'not asked for'); return ask }
const answer = async (message: { id: string }, text: string) => { askOf(message).answer(text); await settle() }
const refuse = async (message: { id: string }, code: string | null) => { askOf(message).refuse(code); await settle() }
async function copy(message: { id: string }) {
  const trigger = bubble(message).querySelector('[data-slot="dropdown-menu-trigger"]')
  assert(trigger, 'missing actions')
  await act(async () => { trigger.dispatchEvent(new PointerEvent('pointerdown', { button: 0, pointerType: 'mouse', bubbles: true })) })
  await settle()
  const item = document.querySelector('[role="menuitem"] .lucide-copy')?.closest<HTMLElement>('[role="menuitem"]')
  assert(item, 'missing copy')
  const possible = item.getAttribute('aria-disabled') !== 'true'
  copied = ''
  await act(async () => possible ? item.click() : document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true })))
  await settle()
  return possible ? copied : null
}

await check('only voice messages offer a transcript, and nothing is asked for without a click', async () => {
  equal([first, sent, silent].map(shown), ['Transcrever', 'Transcrever', 'Transcrever'], 'buttons')
  equal([deleted, image, received[0]].map(box), [null, null, null], 'other messages')
  equal(asks.length, 0, 'requests')
})
await check('the stored text is there after a reload, and is loaded once', async () => {
  equal(loads, [[stored, old, first, sent, silent, failing, late].map(({ id }) => id)], 'loads')
  equal([shown(stored), spoken(stored)], ['Transcriçãolo de ayer', ''], 'text')
})
await check('a click transcribes, and the focus stays in the message', async () => {
  equal(await copy(first), null, 'copy without a text')
  await click('Transcrever', first)
  equal([shown(first), spoken(first)], ['Transcrevendo…', 'Transcrevendo…'], 'pending')
  equal(document.activeElement === box(first), true, 'focus')
  await answer(first, 'nos vemos *mañana* https://example.com/a')
  equal([shown(first), spoken(first)], ['Transcriçãonos vemos mañana https://example.com/a', 'A transcrição está pronta.'], 'done')
  equal(box(first)?.querySelector('a')?.getAttribute('href'), 'https://example.com/a', 'link')
  equal(await copy(first), 'nos vemos *mañana* https://example.com/a', 'copy')
  assert(bubble(first).querySelector('[aria-label="Tempo decorrido"]'), 'the recording is gone')
})
await check('two are transcribed at once, and the others wait for their turn', async () => {
  const before = asks.length
  for (const message of [sent, silent, failing, late]) await click('Transcrever', message)
  equal([sent, silent, failing, late].map(shown), Array(4).fill('Transcrevendo…'), 'pending')
  equal(asks.slice(before).map((ask) => ask.messageId), [sent.id, silent.id], 'first two')
  await answer(sent, 'ya te mando')
  equal(asks.slice(before).map((ask) => ask.messageId), [sent.id, silent.id, failing.id], 'third')
  equal(shown(sent), 'Transcriçãoya te mando', 'a sent voice message')
})
await check('a recording without speech says so', async () => {
  await answer(silent, '')
  equal(shown(silent), 'Nenhuma fala foi encontrada nesta gravação.', 'text')
  equal([line(silent), await copy(silent)], [null, null], 'nothing to translate or to copy')
})
await check('a failure says why, and a click asks again', async () => {
  await refuse(failing, 'AI_NO_TRANSCRIPTION')
  assert(shown(failing)?.startsWith('Nenhum provedor de IA está escolhido para as mensagens de voz.'), `no provider: ${shown(failing)}`)
  equal(box(failing)?.querySelector('a')?.getAttribute('href'), '/account', 'link')
  await click('Tentar novamente', failing)
  equal([shown(failing), document.activeElement === box(failing)], ['Transcrevendo…', true], 'again')
  await refuse(failing, 'AI_RATE_LIMITED')
  assert(box(failing)?.querySelector('[role="alert"]')?.textContent?.includes('está limitando'), 'rate limit')
  equal(box(failing)?.querySelector('a'), null, 'link that does not help')
  await click('Tentar novamente', failing)
  await refuse(failing, null)
  assert(shown(failing)?.startsWith('Não foi possível') && !shown(failing)?.includes('offline'), `offline: ${shown(failing)}`)
  await click('Tentar novamente', failing)
  await refuse(failing, 'AI_AUDIO_TOO_LONG')
  equal(shown(failing), 'Esta gravação é longa demais para transcrever. O limite é de 15 minutos.', 'too long, without a button')
  // Whether another try can work depends on the reason.
  for (const [code, again] of [['MEDIA_UNAVAILABLE', true], ['RATE_LIMITED', true], ['PAYLOAD_TOO_LARGE', false], ['UNSUPPORTED_MEDIA_TYPE', false]] as const) {
    await act(async () => store.set(chatTranscriptsAtom, (all) => ({ ...all, [failing.id]: { state: 'failed', code } })))
    equal(box(failing)?.querySelectorAll('button').length, again ? 1 : 0, code)
  }
})
await check('the text from the other tab comes first, and a lost answer does not undo it', async () => {
  equal(shown(late), 'Transcrevendo…', 'pending')
  await act(async () => store.set(applyTranscriptsAtom, [{ messageId: late.id, text: 'llego tarde' }]))
  equal(shown(late), 'Transcriçãollego tarde', 'event')
  await refuse(late, 'AI_UNAVAILABLE')
  equal(shown(late), 'Transcriçãollego tarde', 'after the failure')
  // Or the answer is lost first, for example at a proxy.
  const lost = voice(639)
  await act(async () => store.set(applyChatMessagesAtom, [lost]))
  await settle()
  await click('Transcrever', lost)
  await refuse(lost, null)
  await act(async () => store.set(applyTranscriptsAtom, [{ messageId: lost.id, text: 'perdido' }]))
  equal([shown(lost), spoken(lost)], ['Transcriçãoperdido', 'A transcrição está pronta.'], 'lost answer')
  // Also for one that this tab did not ask for.
  const other = voice(640)
  await act(async () => store.set(applyChatMessagesAtom, [other]))
  await settle()
  await act(async () => store.set(applyTranscriptsAtom, [{ messageId: other.id, text: 'otra' }]))
  equal([shown(other), spoken(other)], ['Transcriçãootra', ''], 'other tab')
})
await check('the translation covers received voice messages, also an old one that was asked for', async () => {
  const change = (translateIncoming: boolean) => act(async () => { await store.get(updateChatTranslationSettingsAtom).mutateAsync({ sessionId: mockSessionId, conversationId: chat.id, changes: { translateIncoming } }) })
  await act(async () => { store.sub(updateChatTranslationSettingsAtom, () => {}) })
  await change(true)
  await settle()
  equal([shown(first)?.includes('(pt-BR)'), line(first)], [true, 'TraduzidaVer original'], 'translated')
  equal(await copy(first), 'nos vemos *mañana* https://example.com/a (pt-BR)', 'copy')
  await click('Ver original', first)
  equal([shown(first), line(first)], ['Transcriçãonos vemos mañana https://example.com/a', 'Ver tradução'], 'original')
  await click('Ver tradução', first)
  assert(shown(first)?.includes('(pt-BR)'), 'translation')
  // More than 20 texts are newer, so nobody asked for this one yet.
  equal([shown(stored), line(stored)], ['Transcriçãolo de ayer', null], 'earlier')
  await click('Transcrever', old)
  await answer(old, 'hace mucho')
  await settle()
  equal([shown(old), line(old)], ['Transcriçãohace mucho (pt-BR)', 'TraduzidaVer original'], 'old')
  equal(translated.flat().includes(stored.id), false, 'the other old one')
  // The bubble has the translation once.
  equal(bubble(old).textContent?.split('hace mucho').length, 2, 'once')
  equal([shown(sent), line(sent)], ['Transcriçãoya te mando (pt-BR)', 'TraduzidaVer original'], 'a sent voice message')
})
await check('a deleted voice message loses its text', async () => {
  await act(async () => store.set(applyChatMessagesAtom, [{ ...first, media: null, deletedAt: first.sentAt, revision: 2 } as Message]))
  await settle()
  equal([box(first), line(first), bubble(first).textContent?.includes('mañana')], [null, null, false], 'deleted')
})
await check('an answer after the person left the session brings nothing back', async () => {
  const [a, b, c] = [voice(641), voice(642), voice(643)]
  await act(async () => store.set(applyChatMessagesAtom, [a, b, c]))
  await settle()
  for (const message of [a, b, c]) await click('Transcrever', message)
  const before = asks.length
  await act(async () => { store.set(chatTranscriptsAtom, {}); store.set(chatTranslationsAtom, {}) })
  await answer(a, 'tarde')
  await refuse(b, 'AI_UNAVAILABLE')
  equal([asks.length, [a, b, c].map(shown)], [before, Array(3).fill('Transcrever')], 'left')
  // The next one does not wait for those that were left, and an old request that fails says nothing about it.
  await click('Transcrever', c)
  await act(async () => { store.set(chatTranscriptsAtom, {}) })
  await settle()
  await click('Transcrever', c)
  const [old, now] = asks.filter((ask) => ask.messageId === c.id)
  old.refuse('AI_UNAVAILABLE')
  await settle()
  equal(shown(c), 'Transcrevendo…', 'after the old one failed')
  now.answer('ahora sí')
  await settle()
  assert(shown(c)?.startsWith('Transcriçãoahora sí'), `next: ${shown(c)}`)
})
await check('the transcript of one message does not render the others', async () => {
  let changes = 0
  await act(async () => store.set(applyTranscriptsAtom, [{ messageId: sent.id, text: 'ya te mando' }]))
  const stop = store.sub(spokenMessageAtom(sent), () => { changes++ })
  await act(async () => store.set(applyTranscriptsAtom, [{ messageId: 'another', text: 'x' }]))
  stop()
  equal(changes, 0, 'changes')
})
await check('after a reload, the stored texts count for what is translated', async () => {
  // Five voice messages and a newer text. Before, only the text was translated.
  const voices = Array.from({ length: 5 }, (_, index) => voice(650 + index))
  const text = at(660, { text: 'un texto' })
  messages.splice(0, messages.length, ...voices, text)
  storedTexts = Object.fromEntries(voices.map(({ id }, index) => [id, `voz ${index}`]))
  settings = { ...settings, translateIncoming: true, hasTranscripts: true }
  const reloaded = newStore()
  const stops = [reloaded.sub(selectedChatAtom, () => {}), reloaded.sub(chatTranslationEffectAtom, () => {}), reloaded.sub(chatTranscriptsEffectAtom, () => {})]
  await settle()
  await settle()
  const entries = Object.values(reloaded.get(chatTranslationsAtom)).map((entry) => entry.state === 'done' ? entry.text : entry.state)
  equal(entries.sort(), ['un texto (pt-BR)', ...voices.map((_, index) => `voz ${index} (pt-BR)`)], 'translated')
  equal(reloaded.get(chatEarlierTranslationAtom), null, 'nothing earlier')
  for (const stop of stops) stop()
})
await check('an old voice message that was asked for leaves nothing earlier to translate', async () => {
  const [first, ...texts] = [voice(670), ...Array.from({ length: 20 }, (_, index) => at(671 + index, { text: `t ${index}` }))]
  messages.splice(0, messages.length, first, ...texts)
  settings = { ...settings, translateIncoming: true, hasTranscripts: false }
  const page = newStore()
  const stops = [page.sub(selectedChatAtom, () => {}), page.sub(chatTranslationEffectAtom, () => {})]
  await settle()
  await settle()
  storedTexts = { [first.id]: 'viejo' }
  await act(async () => page.set(chatTranscriptsAtom, { [first.id]: { state: 'done', text: 'viejo', asked: true } }))
  await settle()
  equal([translated.at(-1), page.get(chatEarlierTranslationAtom)], [[first.id], null], 'translated, and no button')
  for (const stop of stops) stop()
})
/** Opens the chat in a new tab with the translation on, and tells what was asked for within the first moments. */
async function translatedOnOpen(all: Message[], prepare = (_page: ReturnType<typeof newStore>) => {}) {
  messages.splice(0, messages.length, ...all)
  settings = { ...settings, translateIncoming: true, hasTranscripts: true }
  translated.length = 0
  const page = newStore()
  prepare(page)
  const stops = [page.sub(selectedChatAtom, () => {}), page.sub(chatTranslationEffectAtom, () => {}), page.sub(chatTranscriptsEffectAtom, () => {})]
  for (let i = 0; i < 4; i++) await settle()
  for (const stop of stops) stop()
  return translated.flat()
}
await check('the translation starts although the transcripts cannot be loaded', async () => {
  const text = at(710, { text: 'un texto' })
  failLoads = true
  equal(await translatedOnOpen([voice(709), text]), [text.id], 'translated')
  failLoads = false
})
await check('the translation starts after all of many transcripts', async () => {
  const text = at(860, { text: 'un texto' })
  const voices = Array.from({ length: 101 }, (_, index) => voice(740 + index))
  storedTexts = { [voices[100].id]: 'la última' }
  loads.length = 0
  equal((await translatedOnOpen([...voices, text])).sort(), [voices[100].id, text.id].sort(), 'translated')
  equal(loads.map((ids) => ids.length), [100, 1], 'loads')
})
await check('the translation waits neither for a quiet moment nor for another chat', async () => {
  const [known, fresh] = [voice(870), voice(871)]
  storedTexts = { [fresh.id]: 'nueva' }
  const asked = await translatedOnOpen([known, fresh], (page) => {
    page.set(chatTranscriptsAtom, { [known.id]: { state: 'done', text: 'vieja', asked: false } })
    page.set(transcriptsLoadingAtom, { another: 1 })
  })
  equal(asked.sort(), [known.id, fresh.id].sort(), 'translated')
})
await check('earlier messages are translated in full batches, next to one that was asked for', async () => {
  const [first, asked, ...texts] = [at(880, { text: 'primero' }), voice(881), ...Array.from({ length: 39 }, (_, index) => at(882 + index, { text: `t ${index}` }))]
  storedTexts = {}
  messages.splice(0, messages.length, first, asked, ...texts)
  settings = { ...settings, hasTranscripts: false }
  const page = newStore()
  const stops = [page.sub(selectedChatAtom, () => {}), page.sub(chatTranslationEffectAtom, () => {})]
  await settle()
  await act(async () => page.set(chatTranscriptsAtom, { [asked.id]: { state: 'done', text: 'pedido', asked: true } }))
  await settle()
  await act(async () => page.set(translateEarlierAtom))
  await settle()
  assert(translated.flat().includes(first.id), 'the first one is missing')
  equal(page.get(chatEarlierTranslationAtom), null, 'nothing is left')
  for (const stop of stops) stop()
})
await act(async () => root.unmount())
store.get(queryClientAtom).clear()
document.body.textContent = JSON.stringify(results)
