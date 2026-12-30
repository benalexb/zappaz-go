import { atom, type Getter } from 'jotai'
import { atomEffect } from 'jotai-effect'
import { queryClientAtom } from 'jotai-tanstack-query'
import { toast } from 'sonner'
import { t } from '@/i18n'
import { decodeMentions, encodeMentions, jidUser, separateMentions } from '@/lib/chat/mentions'
import { chatKeys } from '@/lib/chat/merge'
import type { MessageDTO } from '@/lib/chat/schemas'
import {
  type Original,
  originalsBatch,
  type TranslationChanges,
  type TranslationSettings,
} from '@/lib/chat/translation'
import type { ChatMessage } from '@/lib/chat/types'
import { errorText } from '@/lib/error-text'
import {
  getOriginals,
  keepOriginal,
  suggestLanguage,
  translateDraft,
} from '@/services/chat-translation'
import { selectedChatAtom } from './chat-cache'
import { chatTranslationSettingsAtom, updateChatTranslationSettingsAtom } from './chat-translation'
import { chatDraftMentionsAtom, chatDraftsAtom, chatDraftTranslationsAtom } from './ui'

export interface ChatRef {
  sessionId: string
  conversationId: string
  group: boolean
}
const draftKeyOf = ({ sessionId, conversationId }: ChatRef) => `${sessionId}/${conversationId}`

const flagAtom = () => {
  const keys = atom<readonly string[]>([])
  return atom(
    (get) => get(keys),
    (_get, set, key: string, on: boolean) =>
      set(keys, (all) => (on ? [...all, key] : all.filter((item) => item !== key))),
  )
}
/** The chats whose language is being looked for. */
export const suggestingLanguageAtom = flagAtom()
/** The chats with a change under way that decides what Enter does. */
export const savingWritingAtom = flagAtom()

/** The drafts that are being translated. */
const draftRequestsAtom = atom<Record<string, AbortController>>({})
export const translatingDraftsAtom = atom((get) => Object.keys(get(draftRequestsAtom)))
const endDraftRequestAtom = atom(null, (get, set, key: string, request: AbortController) => {
  if (get(draftRequestsAtom)[key] !== request) return
  const { [key]: _, ...rest } = get(draftRequestsAtom)
  set(draftRequestsAtom, rest)
})
/** The draft stays as it is, and can be changed at once. */
export const cancelDraftAtom = atom(null, (get, set, key: string) => {
  const request = get(draftRequestsAtom)[key]
  if (!request) return
  set(endDraftRequestAtom, key, request)
  request.abort()
})

const settingsOf = (get: Getter, { sessionId, conversationId }: ChatRef) =>
  get(queryClientAtom).getQueryData<TranslationSettings>(
    chatKeys.translation(sessionId, conversationId),
  )

/** Puts the translation in the place of the draft. Fails when there is none, and the draft stays. */
export const translateDraftAtom = atom(
  null,
  async (get, set, chat: ChatRef, language: string): Promise<void> => {
    const key = draftKeyOf(chat)
    const draft = get(chatDraftsAtom)[key]
    if (!draft || key in get(draftRequestsAtom)) return
    const chosen = get(chatDraftMentionsAtom)[key] ?? []
    // The provider gets numbers and no names.
    const { text, mentions } = encodeMentions(draft, chosen)
    const request = new AbortController()
    set(draftRequestsAtom, (all) => ({ ...all, [key]: request }))
    try {
      const translation = await translateDraft(
        chat.sessionId,
        chat.conversationId,
        { language, text },
        request.signal,
      )
      if (get(chatDraftsAtom)[key] !== draft) return
      const translated =
        translation === null
          ? draft
          : decodeMentions(
              separateMentions(translation, mentions),
              mentions,
              (user) => chosen.find(({ jid }) => jidUser(jid) === user)?.label,
            ).text
      set(chatDraftTranslationsAtom, (all) => ({
        ...all,
        [key]: { original: draft, language, same: translation === null },
      }))
      set(chatDraftsAtom, (drafts) => ({ ...drafts, [key]: translated }))
    } catch (error) {
      if (!request.signal.aborted) throw error
    } finally {
      set(endDraftRequestAtom, key, request)
    }
  },
)

/** The draft is what the person typed again, and Enter translates it again. */
export const restoreDraftAtom = atom(null, (get, set, key: string) => {
  const translation = get(chatDraftTranslationsAtom)[key]
  if (!translation) return
  set(forgetDraftTranslationAtom, key)
  set(chatDraftsAtom, (drafts) => ({ ...drafts, [key]: translation.original }))
})
/** The draft is no translation any more. */
export const forgetDraftTranslationAtom = atom(null, (_get, set, key: string) =>
  set(chatDraftTranslationsAtom, (all) =>
    Object.fromEntries(Object.entries(all).filter(([other]) => other !== key)),
  ),
)

/** Changes the settings. The first time that a person turns on what they write, a language is looked for. */
export const changeTranslationAtom = atom(
  null,
  async (get, set, chat: ChatRef, changes: TranslationChanges) => {
    const key = draftKeyOf(chat)
    const writing = changes.translateOutgoing !== undefined || changes.writingLanguage !== undefined
    if (writing) {
      set(cancelDraftAtom, key)
      set(savingWritingAtom, key, true)
    }
    try {
      const { sessionId, conversationId } = chat
      await get(updateChatTranslationSettingsAtom).mutateAsync({
        sessionId,
        conversationId,
        changes,
      })
    } catch {
      return // The mutation has told the person.
    } finally {
      if (writing) set(savingWritingAtom, key, false)
    }
    if (changes.translateOutgoing && settingsOf(get, chat)?.writingLanguage === null)
      await set(suggestWritingLanguageAtom, chat)
  },
)

/** Looks for the language of the other person in what they wrote. In a group, the person picks it. */
export const suggestWritingLanguageAtom = atom(null, async (get, set, chat: ChatRef) => {
  const key = draftKeyOf(chat)
  const before = settingsOf(get, chat)?.writingLanguage
  if (chat.group || get(suggestingLanguageAtom).includes(key)) return
  set(suggestingLanguageAtom, key, true)
  try {
    const language = await suggestLanguage(chat.sessionId, chat.conversationId)
    // The person can pick one in the meantime, or go on with the one that they have.
    if (settingsOf(get, chat)?.writingLanguage !== before) return
    if (key in get(draftRequestsAtom) || get(chatDraftTranslationsAtom)[key]) return
    if (language) await set(changeTranslationAtom, chat, { writingLanguage: language })
    else toast.info(t('chat:writing.noSuggestion'))
  } catch (error) {
    toast.error(t('chat:writing.suggestFailed'), {
      description: errorText(error, t('chat:translation.tryLater')),
    })
  } finally {
    set(suggestingLanguageAtom, key, false)
  }
})

/** By message and sent text, because an edited message is no translation of it. `null`: not known. */
export const chatOriginalsAtom = atom<Record<string, string | null>>({})
const originalKey = (messageId: string, sent: string | null) => JSON.stringify([messageId, sent])
export const messageOriginalAtom = (message: ChatMessage) =>
  atom((get) =>
    message.fromMe && !message.deletedAt
      ? (get(chatOriginalsAtom)[originalKey(message.id, message.text)] ?? null)
      : null,
  )

export const applyOriginalsAtom = atom(null, (_get, set, originals: readonly Original[]) =>
  set(chatOriginalsAtom, (all) => ({
    ...all,
    ...Object.fromEntries(
      originals.map(({ messageId, sent, text }) => [originalKey(messageId, sent), text]),
    ),
  })),
)

/** What the person typed for messages that nobody has confirmed yet, by `clientRequestId`. */
export const unconfirmedOriginalsAtom = atom<Record<string, string>>({})

/** Stores what the person typed for a message that was sent. */
export const keepOriginalAtom = atom(null, async (_get, set, message: MessageDTO, text: string) => {
  set(applyOriginalsAtom, [{ messageId: message.id, sent: message.text ?? '', text }])
  try {
    await keepOriginal(message.sessionId, message.conversationId, message.id, text)
  } catch (error) {
    // The message is sent, and the text stays in this tab.
    console.error('Could not store the original of a message:', error)
    toast.error(t('chat:writing.originalNotStored'))
  }
})

/** A message that WhatsApp confirms late still gets what the person typed. */
const lateOriginalsEffectAtom = atomEffect((get, set) => {
  const waiting = get(unconfirmedOriginalsAtom)
  if (!Object.keys(waiting).length) return
  for (const message of get(selectedChatAtom)?.messages ?? []) {
    const id = message.clientRequestId
    if (!id || message.localStatus || waiting[id] === undefined) continue
    set(unconfirmedOriginalsAtom, ({ [id]: _, ...rest }) => rest)
    void set(keepOriginalAtom, message, waiting[id])
  }
})

/** Loads what the person typed for the messages of the open chat, once for each message. */
export const chatOriginalsEffectAtom = atomEffect((get, set) => {
  get(lateOriginalsEffectAtom)
  const chat = get(selectedChatAtom)
  if (!chat || !get(chatTranslationSettingsAtom).data?.hasOriginals) return
  const known = get.peek(chatOriginalsAtom)
  const missing = chat.messages.filter(
    (message: ChatMessage) =>
      message.fromMe &&
      message.type === 'text' &&
      !message.deletedAt &&
      !message.localStatus &&
      !(originalKey(message.id, message.text) in known),
  )
  if (!missing.length) return
  const load = () => {
    set(chatOriginalsAtom, (all) => ({
      ...all,
      ...Object.fromEntries(missing.map((item) => [originalKey(item.id, item.text), null])),
    }))
    for (let i = 0; i < missing.length; i += originalsBatch) {
      const batch = missing.slice(i, i + originalsBatch)
      getOriginals(
        chat.sessionId,
        chat.id,
        batch.map((message) => message.id),
      ).then(
        (originals) => originals.length && set(applyOriginalsAtom, originals),
        (error: unknown) => {
          console.error('Could not load the originals of messages:', error)
          // The next message, or the next visit of the chat, asks for them again.
          const failed = new Set(batch.map((item) => originalKey(item.id, item.text)))
          set(chatOriginalsAtom, (all) =>
            Object.fromEntries(
              Object.entries(all).filter(([key, text]) => text !== null || !failed.has(key)),
            ),
          )
        },
      )
    }
  }
  // Messages that arrive one after the other go together.
  if (!chat.messages.some((message) => originalKey(message.id, message.text) in known)) {
    load()
    return
  }
  const timer = setTimeout(load, 1000)
  return () => clearTimeout(timer)
})
