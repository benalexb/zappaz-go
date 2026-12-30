import type { Atom, PrimitiveAtom, WritableAtom } from 'jotai'
import { atomEffect } from 'jotai-effect'
import { storedBatch, type TranslationSettings } from '@/lib/chat/translation'
import type { ChatMessage } from '@/lib/chat/types'
import { getOriginals, getTranscripts } from '@/services/chat-translation'
import { selectedChatAtom } from './chat-cache'
import {
  applyTranscriptsAtom,
  chatTranscriptsAtom,
  isStored,
  transcriptKey,
  transcriptsLoadingAtom,
} from './chat-transcripts'
import { chatTranslationSettingsAtom, translationWaitsAtom } from './chat-translation'
import { applyOriginalsAtom, chatOriginalsAtom, originalKey } from './chat-writing'

type Known<T> = Record<string, T | null>

/** Loads what the server has for the messages of the open chat, once for each message. */
function storedEffectAtom<T, Item>({
  knownAtom,
  applyAtom,
  loadingAtom,
  exists,
  keyOf,
  load,
}: {
  /** `null`: the server has nothing, or has not answered yet. */
  knownAtom: WritableAtom<Known<T>, [(all: Known<T>) => Known<T>], void>
  applyAtom: WritableAtom<unknown, [readonly Item[]], void>
  /** For what the translation waits for: how many requests of each chat are on their way. */
  loadingAtom?: PrimitiveAtom<Record<string, number>>
  exists: (settings: TranslationSettings) => boolean
  /** `null` for a message that has nothing of this kind. */
  keyOf: (message: ChatMessage) => string | null
  load: (sessionId: string, conversationId: string, messageIds: string[]) => Promise<Item[]>
}): Atom<void> {
  return atomEffect((get, set) => {
    const chat = get(selectedChatAtom)
    const settings = get(chatTranslationSettingsAtom).data
    if (!chat || !settings || !exists(settings)) return
    const known = get.peek(knownAtom)
    const messages = chat.messages.flatMap((message: ChatMessage) => {
      const key = isStored(message) ? keyOf(message) : null
      return key === null ? [] : [{ id: message.id, key }]
    })
    const missing = messages.filter(({ key }) => !(key in known))
    if (!missing.length) return
    const count = (change: number) =>
      loadingAtom &&
      set(loadingAtom, (all) => ({ ...all, [chat.id]: (all[chat.id] ?? 0) + change }))
    const read = () => {
      // Before the keys, or they would look as if the server had answered.
      count(Math.ceil(missing.length / storedBatch))
      set(knownAtom, (all) => ({
        ...Object.fromEntries(missing.map(({ key }) => [key, null])),
        ...all, // one can have arrived in the meantime
      }))
      for (let i = 0; i < missing.length; i += storedBatch) {
        const batch = missing.slice(i, i + storedBatch)
        load(
          chat.sessionId,
          chat.id,
          batch.map(({ id }) => id),
        )
          .then(
            (items) => items.length && set(applyAtom, items),
            (error: unknown) => {
              console.error('Could not load what is stored for messages:', error)
              // The next message after a while asks for them again.
              const failed = new Set(batch.map(({ key }) => key))
              setTimeout(
                () =>
                  set(knownAtom, (all) =>
                    Object.fromEntries(
                      Object.entries(all).filter(
                        ([key, item]) => item !== null || !failed.has(key),
                      ),
                    ),
                  ),
                10_000,
              )
            },
          )
          .finally(() => count(-1))
      }
    }
    // Messages that arrive one after the other go together. In a busy session, that can take long.
    if (missing.length === messages.length || (loadingAtom && get.peek(translationWaitsAtom))) {
      read()
      return
    }
    const timer = setTimeout(read, 1000)
    return () => clearTimeout(timer)
  })
}

/** What the person typed for messages that they sent as a translation. */
export const chatOriginalsEffectAtom = storedEffectAtom({
  knownAtom: chatOriginalsAtom,
  applyAtom: applyOriginalsAtom,
  exists: (settings) => settings.hasOriginals,
  keyOf: (message) =>
    message.fromMe && message.type === 'text' ? originalKey(message.id, message.text) : null,
  load: getOriginals,
})

/** The text of voice messages. */
export const chatTranscriptsEffectAtom = storedEffectAtom({
  knownAtom: chatTranscriptsAtom,
  applyAtom: applyTranscriptsAtom,
  loadingAtom: transcriptsLoadingAtom,
  exists: (settings) => settings.hasTranscripts,
  keyOf: transcriptKey,
  load: getTranscripts,
})
