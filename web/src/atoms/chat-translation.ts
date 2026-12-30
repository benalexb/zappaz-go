import { atom } from 'jotai'
import { atomEffect } from 'jotai-effect'
import { atomWithMutation, atomWithQuery, queryClientAtom } from 'jotai-tanstack-query'
import { toast } from 'sonner'
import { currentLocale, i18n, t } from '@/i18n'
import { ApiError } from '@/lib/api-error'
import { chatKeys } from '@/lib/chat/merge'
import {
  isBeforeStart,
  isTranslatable,
  type Translated,
  type TranslationSettings,
  type TranslationStart,
  type Translations,
  translationBatch,
  translationStart,
} from '@/lib/chat/translation'
import type { ChatMessage } from '@/lib/chat/types'
import { errorText } from '@/lib/error-text'
import {
  getTranslationSettings,
  translateMessages,
  updateTranslationSettings,
} from '@/services/chat-translation'
import {
  chatMessagePagesAtom,
  chatReadsEnabledAtom,
  isTemporaryReadError,
  retryRead,
  retryReadDelay,
  selectedChatAtom,
} from './chat-cache'
import { chatSessionIdAtom, selectedChatIdAtom } from './ui'

export const chatTranslationSettingsAtom = atomWithQuery((get) => {
  const sessionId = get(chatSessionIdAtom) ?? ''
  const conversationId = get(selectedChatIdAtom) ?? ''
  return {
    queryKey: chatKeys.translation(sessionId, conversationId),
    enabled: get(chatReadsEnabledAtom) && !!conversationId,
    retry: retryRead,
    retryDelay: retryReadDelay,
    // Without the settings nothing is translated, and nobody would know why.
    refetchInterval: ({ state }: { state: { error: Error | null } }) =>
      state.error && isTemporaryReadError(state.error) ? 10_000 : false,
    queryFn: ({ signal }) => getTranslationSettings(sessionId, conversationId, signal),
  }
})

export const updateChatTranslationSettingsAtom = atomWithMutation((get) => ({
  mutationFn: (input: {
    sessionId: string
    conversationId: string
    changes: Partial<TranslationSettings>
  }) => updateTranslationSettings(input.sessionId, input.conversationId, input.changes),
  onSuccess: async (settings, { sessionId, conversationId }) => {
    const queryKey = chatKeys.translation(sessionId, conversationId)
    // An answer that is under way can be older than this change.
    await get(queryClientAtom).cancelQueries({ queryKey })
    get(queryClientAtom).setQueryData(queryKey, settings)
  },
  onError: (error: Error) => toast.error(errorText(error, t('chat:translation.saveFailed'))),
}))

const activeLocaleAtom = atom('')
activeLocaleAtom.onMount = (set) => {
  const update = () => set(currentLocale())
  update()
  i18n.on('languageChanged', update)
  return () => i18n.off('languageChanged', update)
}

/** `null` while the messages of the open chat are not translated. */
const readingLanguageAtom = atom((get) => {
  const settings = get(chatTranslationSettingsAtom).data
  const locale = get(activeLocaleAtom) || currentLocale()
  return settings?.translateIncoming ? (settings.readingLanguage ?? locale) : null
})

interface TranslationRun {
  sessionId: string
  conversationId: string
  language: string
  controller: AbortController
}
/** One open chat in one language. All that it reads are plain values, so nothing else starts a new one. */
export const chatTranslationRunAtom = atom((get): TranslationRun | null => {
  const sessionId = get(chatSessionIdAtom)
  const conversationId = get(selectedChatIdAtom)
  const language = get(readingLanguageAtom)
  if (!sessionId || !conversationId || !language) return null
  return { sessionId, conversationId, language, controller: new AbortController() }
})

export type TranslationEntry = { source: string } & (
  | { state: 'pending'; run: TranslationRun }
  | { state: 'done'; text: string | null }
  | { state: 'failed'; code: string | null }
)
export const chatTranslationsAtom = atom<Record<string, TranslationEntry>>({})
const entryKey = (language: string, messageId: string) => `${messageId}/${language}`

/** What the open chat knows about the translation of this text. */
function entryOf(
  entries: Record<string, TranslationEntry>,
  run: TranslationRun | null,
  message: ChatMessage,
) {
  const entry = run ? entries[entryKey(run.language, message.id)] : undefined
  if (entry?.source !== message.text) return null
  // A chat that was closed gives up what it asked for.
  return entry.state === 'pending' && entry.run !== run ? null : entry
}

export const messageTranslationAtom = (message: ChatMessage) =>
  atom((get) =>
    isTranslatable(message)
      ? entryOf(get(chatTranslationsAtom), get(chatTranslationRunAtom), message)
      : null,
  )

export const applyTranslationsAtom = atom(
  null,
  (_get, set, language: string, translations: readonly Translated[]) =>
    set(chatTranslationsAtom, (entries) => {
      const next = { ...entries }
      for (const { messageId, source, text } of translations) {
        const key = entryKey(language, messageId)
        const entry = entries[key]
        // The answer for the text before an edit must not hide the request for the new one.
        if (entry?.state !== 'pending' || entry.source === source)
          next[key] = { state: 'done', source, text }
      }
      return next
    }),
)

/** More requests would take the few connections of the browser, and sending a message would wait for them. */
const maxRequests = 2
const requestsAtom = atom(0)

const askAtom = atom(
  null,
  async (_get, set, run: TranslationRun, messages: readonly ChatMessage[]) => {
    const { sessionId, conversationId, language, controller } = run
    set(chatTranslationsAtom, (entries) => ({
      ...entries,
      ...Object.fromEntries(
        messages.map((message): [string, TranslationEntry] => [
          entryKey(language, message.id),
          { state: 'pending', source: message.text ?? '', run },
        ]),
      ),
    }))
    set(requestsAtom, (count) => count + 1)
    let answer: Translations | null = null
    let code: string | null = null
    try {
      answer = await translateMessages(
        sessionId,
        conversationId,
        { language, messageIds: messages.map((message) => message.id) },
        controller.signal,
      )
    } catch (error) {
      if (error instanceof ApiError) code = error.code ?? null
      else if (!controller.signal.aborted) console.error('Translation failed:', error)
    } finally {
      set(requestsAtom, (count) => count - 1)
    }
    if (answer) set(applyTranslationsAtom, language, answer.translations)
    const codes = new Map(answer?.failures.map((failure) => [failure.messageId, failure.code]))
    set(chatTranslationsAtom, (entries) => {
      const next = { ...entries }
      for (const message of messages) {
        const key = entryKey(language, message.id)
        const entry = next[key]
        // The WebSocket can bring a result first, and a newer text has a request of its own.
        if (entry?.state !== 'pending' || entry.run !== run || entry.source !== message.text)
          continue
        if (controller.signal.aborted) delete next[key]
        else if (answer && !codes.has(message.id))
          // Not a message that the server translates.
          next[key] = { state: 'done', source: entry.source, text: null }
        else
          next[key] = {
            state: 'failed',
            source: entry.source,
            code: codes.get(message.id) ?? code,
          }
      }
      return next
    })
    if (controller.signal.aborted) return
    // One notice, because the same thing is wrong with all of them. The bubbles tell which ones.
    const reasons = answer ? [...codes.values()].filter((item) => item !== tooLong) : [code]
    if (reasons.length)
      toast.error(t('chat:translation.failed'), {
        id: 'chat-translation',
        description: translationErrorText(reasons[0]),
      })
  },
)

export const tooLong = 'AI_TEXT_TOO_LONG'
export const translationErrorText = (code: string | null) =>
  errorText(new ApiError('', 0, code ? { code } : undefined), t('chat:translation.tryLater'))

/** From where on the open chat is translated. */
const startAtom = atom<{ chat: string; from: TranslationStart } | null>(null)
const openChatAtom = atom((get) => `${get(chatSessionIdAtom)}/${get(selectedChatIdAtom)}`)

const abortEffectAtom = atomEffect((get) => {
  const run = get(chatTranslationRunAtom)
  if (run) return () => run.controller.abort()
})

/** Asks once for each text. What failed waits for the person, and what finds no free request for the next one. */
export const chatTranslationEffectAtom = atomEffect((get, set) => {
  get(abortEffectAtom)
  const free = maxRequests - get(requestsAtom)
  const run = get(chatTranslationRunAtom)
  if (!run || !get(chatMessagePagesAtom).data) return
  const messages = get(selectedChatAtom)?.messages
  // An empty chat starts with its first messages.
  if (!messages?.length) return
  const chat = get(openChatAtom)
  let start = get(startAtom)
  if (start?.chat !== chat) {
    start = { chat, from: translationStart(messages) ?? messages[messages.length - 1] }
    set(startAtom, start)
  }
  const { from } = start
  const entries = get.peek(chatTranslationsAtom)
  const missing = messages.filter(
    (message) =>
      isTranslatable(message) && !isBeforeStart(message, from) && !entryOf(entries, run, message),
  )
  // The newest first, because they are on the screen.
  for (let i = 0; i < free && missing.length; i++)
    void set(askAtom, run, missing.splice(-translationBatch))
})

/** The first translated message, when there are earlier ones that a click can translate. */
export const chatEarlierTranslationAtom = atom((get) => {
  const run = get(chatTranslationRunAtom)
  const start = get(startAtom)
  const messages = get(selectedChatAtom)?.messages
  if (!run || !messages || start?.chat !== get(openChatAtom)) return null
  const { from } = start
  if (!translationStart(messages, from)) return null
  return messages.find((message) => !isBeforeStart(message, from))?.id ?? null
})

export const translateEarlierAtom = atom(null, (get, set) => {
  const start = get(startAtom)
  const messages = get(selectedChatAtom)?.messages
  const from = start && messages && translationStart(messages, start.from)
  if (from) set(startAtom, { ...start, from })
})

/** Tries this message, and then the others that failed. */
export const translateAgainAtom = atom(null, (get, set, message: ChatMessage) => {
  const run = get(chatTranslationRunAtom)
  if (!run) return
  const entries = get(chatTranslationsAtom)
  const others = (get(selectedChatAtom)?.messages ?? []).filter((item) => {
    const entry = entryOf(entries, run, item)
    return item.id !== message.id && entry?.state === 'failed' && entry.code !== tooLong
  })
  const next = { ...entries }
  for (const other of others) delete next[entryKey(run.language, other.id)]
  set(chatTranslationsAtom, next)
  // Alone, because the provider can refuse a request for one of the messages in it. It also wakes the effect for the
  // others.
  void set(askAtom, run, [message])
})
