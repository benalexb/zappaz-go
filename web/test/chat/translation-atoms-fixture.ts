import '../support/pt-br'
import { mock } from 'bun:test'
import { strict as assert } from 'node:assert'
import { environmentManager, QueryClient } from '@tanstack/react-query'
import { AxiosError, CanceledError, type InternalAxiosRequestConfig } from 'axios'
import { createStore } from 'jotai/vanilla'
import { queryClientAtom } from 'jotai-tanstack-query'
import ptBR from '../../src/locales/pt-BR'
import en from '../../src/locales/en'
import { mockConversations, mockMessage, mockSessionId } from './mock-data.ts'

// A server renders once and reads nothing again.
environmentManager.setIsServer(() => false)
// The waits before another try of a request, 500 times shorter.
const { setTimeout: realTimeout, setInterval: realInterval } = globalThis
const shorter = (delay = 0) => (delay >= 1000 && delay <= 10_000 ? delay / 500 : delay)
globalThis.setTimeout = ((run: () => void, delay?: number) => realTimeout(run, shorter(delay))) as typeof setTimeout
globalThis.setInterval = ((run: () => void, delay?: number) => realInterval(run, shorter(delay))) as typeof setInterval

const notices: { text: string; id?: string; description?: string }[] = []
mock.module('sonner', () => ({
  toast: {
    error: (text: string, options?: { id: string; description: string }) =>
      notices.push({ text, ...options }),
  },
}))
const { activateLocale } = await import('../../src/i18n')
const { api } = await import('../../src/lib/api-client.ts')
const ui = await import('../../src/atoms/ui.ts')
const cache = await import('../../src/atoms/chat-cache.ts')
const atoms = await import('../../src/atoms/chat-translation.ts')

const chat = mockConversations[0].id
const otherChat = mockConversations[1].id
const at = (value: number, overrides: Parameters<typeof mockMessage>[2] = {}, id = chat) =>
  mockMessage(value, id, {
    text: `text ${value}`,
    orderAt: new Date(Date.UTC(2026, 9, 31, 12, 0, value)).toISOString(),
    ...overrides,
  })
type Message = ReturnType<typeof at>
type Ask = { chat: string; language: string; messageIds: string[]; signal: AbortSignal }
type Answer = (ask: Ask) => unknown

const until = async (done: () => boolean, what: string) => {
  for (const end = performance.now() + 4000; !done(); await Bun.sleep(1))
    assert.ok(performance.now() < end, `timed out: ${what}`)
}
/** Long enough for a request that must not come. */
const quiet = () => Bun.sleep(20)

const writing = { translateOutgoing: false, writingLanguage: null, hasOriginals: false, hasTranscripts: false }

/** One tab with a chat open, and the server behind it. */
function open(
  messages: Message[],
  settings = { translateIncoming: true, readingLanguage: 'en' as string | null },
  readSettings?: () => Promise<unknown>,
) {
  const store = createStore()
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: Infinity }, mutations: { retry: false, gcTime: Infinity } },
  })
  const tab = {
    store,
    settings,
    asks: [] as Ask[],
    patches: [] as unknown[],
    failPatch: false,
    // The other half of the settings is for what the person writes.
    readSettings: readSettings ?? (async (): Promise<unknown> => tab.settings),
    reads: 0,
    textOf: (id: string) =>
      store.get(cache.selectedChatAtom)?.messages.find((item) => item.id === id)?.text ?? '',
    /** What the server answers. By default, everything is translated. */
    answer: ((ask) => ({
      translations: ask.messageIds.map((id) => tab.translated(id, ask.language)),
      failures: [],
    })) as Answer,
    translated: (messageId: string, language = 'en') => ({
      messageId,
      source: tab.textOf(messageId),
      text: `${tab.textOf(messageId)} in ${language}`,
    }),
    entry: (message: Message) => store.get(atoms.messageTranslationAtom({ ...message, text: tab.textOf(message.id) })),
    text: (message: Message) => {
      const entry = tab.entry(message)
      return entry?.state === 'done' ? entry.text : entry?.state
    },
    change: (changes: Partial<typeof settings>) =>
      store.get(atoms.updateChatTranslationSettingsAtom).mutate({ sessionId: mockSessionId, conversationId: chat, changes }),
    /** The server answers a request only when its function in the list is called, with what it read before. */
    hold: () => {
      const answers: (() => void)[] = []
      const send = tab.answer
      tab.answer = (ask) => {
        const answer = send(ask)
        return new Promise((resolve) => answers.push(() => resolve(answer)))
      }
      return answers
    },
    close: () => {},
  }
  const reply = (config: InternalAxiosRequestConfig, data: unknown, more = {}) => ({
    config, data: { status: 'success', data, ...more }, status: 200, statusText: 'OK', headers: {},
  })
  const page = { page: { nextCursor: null, hasMore: false } }
  api.defaults.adapter = async (config) => {
    const url = config.url ?? ''
    const id = url.split('/conversations/')[1]?.split('/')[0]
    if (url.endsWith('/settings')) {
      if (config.method !== 'patch') {
        tab.reads++
        return reply(config, { ...writing, ...((await tab.readSettings()) as object) })
      }
      if (tab.failPatch) throw refusal('INTERNAL_ERROR', 500, config)
      const changes = JSON.parse(config.data)
      tab.patches.push(changes)
      tab.settings = { ...tab.settings, ...changes }
      return reply(config, { ...writing, ...tab.settings })
    }
    if (url.endsWith('/translations')) {
      const signal = config.signal as AbortSignal
      const ask = { chat: id, signal, ...JSON.parse(config.data) } as Ask
      tab.asks.push(ask)
      const stopped = new Promise<never>((_, reject) =>
        signal.addEventListener('abort', () => reject(new CanceledError())),
      )
      return reply(config, await Promise.race([tab.answer(ask), stopped]))
    }
    if (url.endsWith('/messages'))
      return reply(config, messages.filter((message) => message.conversationId === id).toReversed(), { ...page, boundaries: { first: null, last: null } })
    if (id) return reply(config, mockConversations.find((item) => item.id === id))
    return reply(config, mockConversations.slice(0, 2), page)
  }
  store.set(queryClientAtom, client)
  store.set(ui.chatSessionIdAtom, mockSessionId)
  store.set(cache.chatSubscribedAtom, true)
  store.set(cache.chatSubscribedSessionIdAtom, mockSessionId)
  store.set(ui.selectedChatIdAtom, chat)
  const stops = [
    cache.selectedChatAtom,
    cache.chatConversationPagesAtom,
    atoms.chatTranslationSettingsAtom,
    atoms.updateChatTranslationSettingsAtom,
    atoms.chatTranslationsAtom,
    atoms.chatEarlierTranslationAtom,
    atoms.chatTranslationEffectAtom,
  ].map((item) => store.sub(item as typeof cache.selectedChatAtom, () => {}))
  tab.close = () => {
    for (const stop of stops) stop()
    client.clear()
  }
  return tab
}
function refusal(code: string, status: number, config = {} as InternalAxiosRequestConfig) {
  return new AxiosError('refused', undefined, config, null, {
    config, data: { error: { code, message: 'technical text' } }, status, statusText: '', headers: {},
  })
}
const ids = (messages: Message[]) => messages.map((message) => message.id)

async function check(name: string, run: () => Promise<void>) {
  notices.length = 0
  await run()
  console.log(name)
}

await check('off by default, and on after a change', async () => {
  const message = at(1)
  const tab = open([message], { translateIncoming: false, readingLanguage: null })
  await until(() => !!tab.store.get(cache.selectedChatAtom)?.messages.length, 'messages')
  await quiet()
  assert.equal(tab.asks.length, 0)
  assert.equal(tab.entry(message), null)
  tab.change({ translateIncoming: true })
  await until(() => tab.text(message) === 'text 1 in pt-BR', 'translation')
  assert.deepEqual(tab.patches, [{ translateIncoming: true }])
  tab.change({ translateIncoming: false })
  await until(() => tab.entry(message) === null, 'original')
  tab.close()
})

await check('a change that fails leaves the settings as they were', async () => {
  const tab = open([at(1)])
  await until(() => tab.text(at(1)) === 'text 1 in en', 'translation')
  tab.failPatch = true
  tab.change({ translateIncoming: false })
  await until(() => notices.length === 1, 'notice')
  assert.equal(notices[0].text, 'Não foi possível salvar as configurações de tradução.')
  assert.equal(tab.text(at(1)), 'text 1 in en')
  tab.close()
})

await check('the latest 20 first, and earlier ones on a click', async () => {
  const messages = Array.from({ length: 45 }, (_, index) => at(index + 1))
  const tab = open([...messages, at(50, { fromMe: true }), at(51, { type: 'image' })])
  await until(() => tab.text(messages[44]) === 'text 45 in en', 'latest')
  assert.deepEqual(tab.asks.map((ask) => ask.messageIds), [ids(messages.slice(25))])
  assert.equal(tab.entry(messages[24]), null)
  assert.equal(tab.store.get(atoms.chatEarlierTranslationAtom), messages[25].id)
  tab.store.set(atoms.translateEarlierAtom)
  await until(() => tab.text(messages[5]) === 'text 6 in en', 'earlier')
  assert.deepEqual(tab.asks[1].messageIds, ids(messages.slice(5, 25)))
  assert.equal(tab.store.get(atoms.chatEarlierTranslationAtom), messages[5].id)
  tab.store.set(atoms.translateEarlierAtom)
  await until(() => tab.text(messages[0]) === 'text 1 in en', 'first')
  assert.deepEqual(tab.asks[2].messageIds, ids(messages.slice(0, 5)))
  assert.equal(tab.store.get(atoms.chatEarlierTranslationAtom), null)
  await quiet()
  assert.equal(tab.asks.length, 3)
  tab.close()
})

await check('a new message is translated alone', async () => {
  const tab = open([at(1)])
  await until(() => tab.text(at(1)) === 'text 1 in en', 'first')
  tab.store.set(cache.applyChatMessagesAtom, [at(2)])
  await until(() => tab.text(at(2)) === 'text 2 in en', 'new')
  tab.store.set(cache.applyChatMessagesAtom, [at(3, { fromMe: true })])
  await quiet()
  assert.deepEqual(tab.asks.map((ask) => ask.messageIds), [[at(1).id], [at(2).id]])
  tab.close()
})

await check('the first message of an empty chat is translated', async () => {
  const tab = open([])
  await until(() => !!tab.store.get(cache.chatMessagePagesAtom).data, 'empty page')
  await quiet()
  tab.store.set(cache.applyChatMessagesAtom, [at(2)])
  await until(() => tab.text(at(2)) === 'text 2 in en', 'new')
  tab.close()
})

await check('an edit asks again, and a late answer for the old text is not shown', async () => {
  const tab = open([at(1)])
  const answers = tab.hold()
  await until(() => answers.length === 1, 'request')
  assert.equal(tab.text(at(1)), 'pending')
  tab.store.set(cache.applyChatMessagesAtom, [at(1, { text: 'edited', revision: 2 })])
  await until(() => answers.length === 2, 'second request')
  answers[1]()
  await until(() => tab.text(at(1)) === 'edited in en', 'new text')
  tab.store.set(cache.applyChatMessagesAtom, [at(1, { text: 'again', revision: 3 })])
  await until(() => answers.length === 3, 'third request')
  answers[0]()
  await quiet()
  assert.equal(answers.length, 3)
  answers[2]()
  await until(() => tab.text(at(1)) === 'again in en', 'last text')
  tab.close()
})

await check('the answer for the old text comes first, and the new one can still fail', async () => {
  const tab = open([at(1)])
  const answers = tab.hold()
  await until(() => answers.length === 1, 'request')
  tab.answer = () => new Promise((_, reject) => answers.push(() => reject(refusal('AI_UNAVAILABLE', 502))))
  tab.store.set(cache.applyChatMessagesAtom, [at(1, { text: 'edited', revision: 2 })])
  await until(() => answers.length === 2, 'second request')
  answers[0]()
  await quiet()
  assert.equal(tab.text(at(1)), 'pending')
  answers[1]()
  await until(() => tab.text(at(1)) === 'failed', 'failure')
  tab.store.set(cache.applyChatMessagesAtom, [at(2, { fromMe: true })])
  await quiet()
  assert.equal(answers.length, 2)
  tab.close()
})

await check('an answer for the old text that comes last does not hide the new one', async () => {
  const tab = open([at(1)])
  const answers = tab.hold()
  await until(() => answers.length === 1, 'request')
  tab.store.set(cache.applyChatMessagesAtom, [at(1, { text: 'edited', revision: 2 })])
  await until(() => answers.length === 2, 'second request')
  answers[1]()
  await until(() => tab.text(at(1)) === 'edited in en', 'translation')
  answers[0]()
  await quiet()
  assert.equal(tab.text(at(1)), 'edited in en')
  tab.store.set(cache.applyChatMessagesAtom, [at(2, { fromMe: true })])
  await quiet()
  assert.equal(answers.length, 2)
  tab.close()
})

await check('each visit starts with the latest 20', async () => {
  const before = Array.from({ length: 25 }, (_, index) => at(index + 1))
  const since = Array.from({ length: 25 }, (_, index) => at(index + 26))
  const messages = [...before]
  const tab = open(messages)
  const works = tab.answer
  tab.answer = (ask) => ({
    translations: [],
    failures: ask.messageIds.map((messageId) => ({ messageId, code: 'AI_NO_CREDIT' })),
  })
  await until(() => tab.text(before[24]) === 'failed', 'first visit')
  tab.store.set(ui.selectedChatIdAtom, otherChat)
  await quiet()
  messages.push(...since)
  await tab.store.get(queryClientAtom).invalidateQueries()
  tab.store.set(ui.selectedChatIdAtom, chat)
  await until(() => tab.text(since[24]) === 'failed', 'second visit')
  await quiet()
  assert.deepEqual(tab.asks.map((ask) => ask.messageIds), [ids(before.slice(5)), ids(since.slice(5))])
  // Another try leaves the ones from before as they are.
  tab.answer = works
  tab.store.set(atoms.translateAgainAtom, since[24])
  await until(() => tab.text(since[5]) === `${since[5].text} in en`, 'retry')
  await quiet()
  assert.deepEqual(tab.asks.slice(2).map((ask) => ask.messageIds), [[since[24].id], ids(since.slice(5, 24))])
  assert.equal(tab.text(before[24]), 'failed')
  notices.length = 0
  tab.close()
})

await check('two requests at once, and what waits for them goes together', async () => {
  const tab = open([at(1)])
  const answers = tab.hold()
  await until(() => answers.length === 1, 'first')
  const later = Array.from({ length: 30 }, (_, index) => at(index + 2))
  for (const message of later) {
    tab.store.set(cache.applyChatMessagesAtom, [message])
    await Bun.sleep(0)
  }
  await quiet()
  assert.deepEqual(tab.asks.map((ask) => ask.messageIds), [[at(1).id], [later[0].id]])
  // The ones that wait look the same as the ones that are asked for.
  assert.ok(later.every((message) => tab.text(message) === 'pending'))
  answers[1]()
  await until(() => answers.length === 3, 'the newest that waited')
  assert.deepEqual(tab.asks[2].messageIds, ids(later.slice(-20)))
  answers[0]()
  await until(() => answers.length === 4, 'the rest')
  assert.deepEqual(tab.asks[3].messageIds, ids(later.slice(1, -20)))
  answers[2]()
  answers[3]()
  await until(() => [at(1), ...later].every((message) => tab.text(message) === `${message.text} in en`), 'all of them')
  await quiet()
  assert.equal(answers.length, 4)
  tab.close()
})

await check('an import into an empty chat translates the latest 20', async () => {
  const messages = Array.from({ length: 30 }, (_, index) => at(index + 1))
  const tab = open([])
  await until(() => !!tab.store.get(cache.chatMessagePagesAtom).data, 'empty page')
  await quiet()
  tab.store.set(cache.applyChatMessagesAtom, messages)
  await until(() => tab.text(messages[29]) === 'text 30 in en', 'translation')
  await quiet()
  assert.deepEqual(tab.asks.map((ask) => ask.messageIds), [ids(messages.slice(10))])
  assert.equal(tab.store.get(atoms.chatEarlierTranslationAtom), messages[10].id)
  tab.close()
})

await check('without a received text, only what comes later is translated', async () => {
  const tab = open([at(2, { fromMe: true }), at(5, { fromMe: true })])
  await until(() => !!tab.store.get(cache.selectedChatAtom)?.messages.length, 'messages')
  await quiet()
  // Older messages, from another page or from the phone.
  tab.store.set(cache.applyChatMessagesAtom, [at(3), at(4)])
  await quiet()
  assert.equal(tab.asks.length, 0)
  tab.store.set(cache.applyChatMessagesAtom, [at(6)])
  await until(() => tab.text(at(6)) === 'text 6 in en', 'translation')
  assert.deepEqual(tab.asks.map((ask) => ask.messageIds), [[at(6).id]])
  tab.close()
})

await check('settings that cannot be read are read again', async () => {
  const tab = open([at(1)], undefined, () => Promise.reject(refusal('INTERNAL_SERVER_ERROR', 503)))
  await until(() => tab.reads > 5, 'more than one round of tries')
  tab.readSettings = async () => tab.settings
  await until(() => tab.text(at(1)) === 'text 1 in en', 'translation')
  const reads = tab.reads
  await Bun.sleep(60)
  assert.equal(tab.reads, reads)
  tab.close()
})

await check('a slow read of the settings does not undo a change', async () => {
  const tab = open([at(1)])
  await until(() => tab.text(at(1)) === 'text 1 in en', 'translation')
  let release = (_: unknown) => {}
  const before = tab.settings
  tab.readSettings = () => new Promise((resolve) => { release = resolve })
  const reads = tab.reads
  void tab.store.get(atoms.chatTranslationSettingsAtom).refetch()
  await until(() => tab.reads > reads, 'read')
  tab.change({ translateIncoming: false })
  await until(() => tab.entry(at(1)) === null, 'off')
  release(before)
  await quiet()
  assert.equal(tab.entry(at(1)), null)
  tab.close()
})

await check('a deleted message shows no translation', async () => {
  const tab = open([at(1)])
  await until(() => tab.text(at(1)) === 'text 1 in en', 'translation')
  const deleted = at(1, { text: null, deletedAt: at(1).sentAt, revision: 2 })
  tab.store.set(cache.applyChatMessagesAtom, [deleted])
  assert.equal(tab.store.get(atoms.messageTranslationAtom(deleted)), null)
  await quiet()
  assert.equal(tab.asks.length, 1)
  tab.close()
})

await check('a failure says why once and waits for the person', async () => {
  const messages = Array.from({ length: 3 }, (_, index) => at(index + 1))
  const tab = open(messages)
  const works = tab.answer
  tab.answer = (ask) => ({
    translations: [tab.translated(messages[0].id)],
    failures: ask.messageIds.slice(1).map((messageId) => ({ messageId, code: 'AI_NO_CREDIT' })),
  })
  await until(() => tab.text(messages[2]) === 'failed', 'failure')
  assert.equal(tab.text(messages[0]), 'text 1 in en')
  assert.deepEqual(notices, [
    {
      text: 'Algumas mensagens não foram traduzidas',
      id: 'chat-translation',
      description: ptBR.catalog.errors.codes.AI_NO_CREDIT,
    },
  ])
  // A new message is asked for, and what failed is not.
  tab.answer = works
  tab.store.set(cache.applyChatMessagesAtom, [at(4)])
  await until(() => tab.text(at(4)) === 'text 4 in en', 'new message')
  await quiet()
  assert.equal(tab.asks.length, 2)
  assert.equal(tab.text(messages[1]), 'failed')
  // The one that the person chose goes alone.
  tab.store.set(atoms.translateAgainAtom, tab.store.get(cache.selectedChatAtom)!.messages[1])
  await until(() => tab.text(messages[1]) === 'text 2 in en' && tab.text(messages[2]) === 'text 3 in en', 'retry')
  assert.deepEqual(tab.asks.slice(2).map((ask) => ask.messageIds), [[messages[1].id], [messages[2].id]])
  tab.close()
})

await check('a request that fails as a whole marks all of its messages', async () => {
  const tab = open([at(1), at(2)])
  tab.answer = () => Promise.reject(refusal('AI_NOT_CONNECTED', 409))
  await until(() => tab.text(at(2)) === 'failed', 'failure')
  assert.equal(tab.text(at(1)), 'failed')
  assert.equal(notices[0].description, ptBR.catalog.errors.codes.AI_NOT_CONNECTED)
  await quiet()
  assert.equal(tab.asks.length, 1)
  // Without an answer there is no code.
  tab.answer = () => Promise.reject(new AxiosError('Network Error'))
  tab.store.set(atoms.translateAgainAtom, tab.store.get(cache.selectedChatAtom)!.messages[1])
  await until(() => notices.length === 3, 'both requests')
  assert.equal(notices[2].description, 'Tente novamente mais tarde.')
  tab.close()
})

await check('a message that is too long is not a failure to try again', async () => {
  const tab = open([at(1), at(2)])
  const works = tab.answer
  tab.answer = (ask) => ({ translations: [], failures: ask.messageIds.map((messageId, index) => ({ messageId, code: index ? 'AI_UNAVAILABLE' : atoms.tooLong })) })
  await until(() => tab.text(at(2)) === 'failed', 'failure')
  assert.equal(notices.length, 1)
  tab.answer = works
  tab.store.set(atoms.translateAgainAtom, tab.store.get(cache.selectedChatAtom)!.messages[1])
  await until(() => tab.text(at(2)) === 'text 2 in en', 'retry')
  await quiet()
  assert.equal(tab.asks.length, 2)
  assert.deepEqual(tab.entry(at(1)), { state: 'failed', code: atoms.tooLong })
  tab.close()
})

await check('only messages that are too long give no notice', async () => {
  const tab = open([at(1)])
  tab.answer = (ask) => ({ translations: [], failures: [{ messageId: ask.messageIds[0], code: atoms.tooLong }] })
  await until(() => tab.text(at(1)) === 'failed', 'failure')
  assert.deepEqual(notices, [])
  tab.close()
})

await check('a message that the server leaves out stays as it is', async () => {
  const tab = open([at(1)])
  tab.answer = () => ({ translations: [], failures: [] })
  await until(() => tab.text(at(1)) === null, 'nothing to translate')
  await quiet()
  assert.equal(tab.asks.length, 1)
  assert.deepEqual(notices, [])
  tab.close()
})

await check('another chat stops the requests, and coming back asks again', async () => {
  const tab = open([at(1), at(9, {}, otherChat)])
  const works = tab.answer
  tab.answer = () => new Promise(() => {})
  await until(() => tab.asks.length === 1, 'request')
  tab.answer = works
  tab.store.set(ui.selectedChatIdAtom, otherChat)
  await until(() => tab.asks.length === 2, 'request of the other chat')
  assert.equal(tab.asks[0].signal.aborted, true)
  assert.equal(tab.asks[1].chat, otherChat)
  assert.equal(tab.asks[1].signal.aborted, false)
  tab.store.set(ui.selectedChatIdAtom, chat)
  await until(() => tab.text(at(1)) === 'text 1 in en', 'translation')
  assert.equal(tab.asks.length, 3)
  // What is known is not asked for again.
  tab.store.set(ui.selectedChatIdAtom, otherChat)
  await quiet()
  assert.equal(tab.asks.length, 3)
  assert.deepEqual(notices, [])
  tab.close()
})

await check('another language asks again, and going back uses what is known', async () => {
  const tab = open([at(1)])
  await until(() => tab.text(at(1)) === 'text 1 in en', 'English')
  tab.change({ readingLanguage: 'paraguayan spanish' })
  await until(() => tab.text(at(1)) === 'text 1 in paraguayan spanish', 'own words')
  tab.change({ readingLanguage: 'en' })
  await until(() => tab.text(at(1)) === 'text 1 in en', 'English again')
  await quiet()
  assert.deepEqual(tab.asks.map((ask) => ask.language), ['en', 'paraguayan spanish'])
  tab.close()
})

await check('without a choice the language follows the interface', async () => {
  const tab = open([at(1)], { translateIncoming: true, readingLanguage: null })
  await until(() => tab.text(at(1)) === 'text 1 in pt-BR', 'Portuguese')
  activateLocale('en', en)
  await until(() => tab.text(at(1)) === 'text 1 in en', 'English')
  activateLocale('pt-BR', ptBR)
  await until(() => tab.text(at(1)) === 'text 1 in pt-BR', 'Portuguese again')
  tab.close()
})

await check('a result of another tab is shown, and the own failure does not hide it', async () => {
  const tab = open([at(1)])
  let fail = (_: Error) => {}
  tab.answer = () => new Promise((_, reject) => { fail = reject })
  await until(() => tab.asks.length === 1, 'request')
  tab.store.set(atoms.applyTranslationsAtom, 'en', [tab.translated(at(1).id)])
  assert.equal(tab.text(at(1)), 'text 1 in en')
  fail(refusal('AI_UNAVAILABLE', 502))
  await until(() => notices.length === 1, 'notice')
  assert.equal(tab.text(at(1)), 'text 1 in en')
  // A result in a language that is not shown changes nothing here.
  tab.store.set(atoms.applyTranslationsAtom, 'fr', [{ ...tab.translated(at(1).id), text: 'bonjour' }])
  assert.equal(tab.text(at(1)), 'text 1 in en')
  tab.close()
})

await check('a result for a text that this tab does not have yet waits for the text', async () => {
  const tab = open([at(1)])
  await until(() => tab.text(at(1)) === 'text 1 in en', 'translation')
  tab.store.set(atoms.applyTranslationsAtom, 'en', [{ messageId: at(1).id, source: 'edited', text: 'edited in en' }])
  await quiet()
  tab.store.set(cache.applyChatMessagesAtom, [at(1, { text: 'edited', revision: 2 })])
  assert.equal(tab.text(at(1)), 'edited in en')
  await quiet()
  assert.equal(tab.asks.length, 1)
  tab.close()
})
