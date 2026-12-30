import { atom, type Getter } from 'jotai'
import { atomEffect } from 'jotai-effect'
import { queryClientAtom } from 'jotai-tanstack-query'
import { toast } from 'sonner'
import { t } from '@/i18n'
import { decodeMentions, encodeMentions, jidUser } from '@/lib/chat/mentions'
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
/** The drafts that are being translated, and the chats whose language is being looked for. */
export const translatingDraftsAtom = flagAtom()
export const suggestingLanguageAtom = flagAtom()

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
    if (!draft || get(translatingDraftsAtom).includes(key)) return
    const chosen = get(chatDraftMentionsAtom)[key] ?? []
    // The provider gets numbers and no names.
    const { text, mentions } = encodeMentions(draft, chosen)
    set(translatingDraftsAtom, key, true)
    try {
      const translation = await translateDraft(chat.sessionId, chat.conversationId, {
        language,
        text,
      })
      const now = settingsOf(get, chat)
      // The person signed out, or changed their mind.
      if (get(chatDraftsAtom)[key] !== draft) return
      if (!now?.translateOutgoing || now.writingLanguage !== language) return
      const translated =
        translation === null
          ? draft
          : decodeMentions(
              translation,
              mentions,
              (user) => chosen.find(({ jid }) => jidUser(jid) === user)?.label,
            ).text
      set(chatDraftTranslationsAtom, (all) => ({
        ...all,
        [key]: { original: draft, language, same: translation === null },
      }))
      set(chatDraftsAtom, (drafts) => ({ ...drafts, [key]: translated }))
    } finally {
      set(translatingDraftsAtom, key, false)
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

/** Changes the settings and what depends on them. A translation into another language is of no use. */
export const changeTranslationAtom = atom(
  null,
  async (get, set, chat: ChatRef, changes: TranslationChanges) => {
    try {
      const { sessionId, conversationId } = chat
      await get(updateChatTranslationSettingsAtom).mutateAsync({
        sessionId,
        conversationId,
        changes,
      })
    } catch {
      return // The mutation has told the person.
    }
    if (changes.writingLanguage !== undefined || changes.translateOutgoing === false)
      set(restoreDraftAtom, draftKeyOf(chat))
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
    // The person can pick one in the meantime.
    if (settingsOf(get, chat)?.writingLanguage !== before) return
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

/** Loads what the person typed for the messages of the open chat, once for each message. */
export const chatOriginalsEffectAtom = atomEffect((get, set) => {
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
  set(chatOriginalsAtom, (all) => ({
    ...all,
    ...Object.fromEntries(missing.map((item) => [originalKey(item.id, item.text), null])),
  }))
  for (let i = 0; i < missing.length; i += originalsBatch) {
    const ids = missing.slice(i, i + originalsBatch).map((message) => message.id)
    getOriginals(chat.sessionId, chat.id, ids).then(
      (originals) => originals.length && set(applyOriginalsAtom, originals),
      // The messages are there as they were sent, and the next start of the page asks again.
      (error: unknown) => console.error('Could not load the originals of messages:', error),
    )
  }
})
