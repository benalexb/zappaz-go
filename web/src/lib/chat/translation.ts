import { z } from 'zod'
import type { MessageDTO } from './schemas'
import type { ChatMessage } from './types'

export const translationSettingsSchema = z.object({
  translateIncoming: z.boolean(),
  /** `null` is the language of the interface. */
  readingLanguage: z.string().nullable(),
})
export type TranslationSettings = z.infer<typeof translationSettingsSchema>

/** `source` is the text that was translated. A `null` text needs no translation. */
const translatedSchema = z.object({
  messageId: z.uuid(),
  source: z.string(),
  text: z.string().nullable(),
})
export type Translated = z.infer<typeof translatedSchema>

export const translationsSchema = z.object({
  translations: z.array(translatedSchema),
  failures: z.array(z.object({ messageId: z.uuid(), code: z.string() })),
})
export type Translations = z.infer<typeof translationsSchema>

export const translationSettingsEventSchema = z.object({
  conversationId: z.uuid(),
  settings: translationSettingsSchema,
})
export const translationUpdateEventSchema = z.object({
  conversationId: z.uuid(),
  language: z.string(),
  translations: z.array(translatedSchema),
})

/** How many messages one request can have, and how many are translated when a chat opens. */
export const translationBatch = 20
export const maxLanguageLength = 100

/** The languages to pick from. A person can also describe any other in their own words. */
export const commonLanguages = [
  ...['en', 'es', 'pt-BR', 'pt-PT', 'fr', 'de', 'it', 'nl', 'ca', 'gn', 'ro', 'el', 'pl', 'cs'],
  ...['hu', 'ru', 'uk', 'tr', 'ar', 'he', 'fa', 'hi', 'bn', 'ur', 'id', 'ms', 'vi', 'th'],
  ...['zh-Hans', 'zh-Hant', 'ja', 'ko', 'sv', 'da', 'nb', 'fi', 'sw', 'fil'],
]

/** The name of a language in the language of the interface, or the words of the person. */
export function languageName(language: string, locale: string): string {
  if (!commonLanguages.includes(language)) return language
  const name = new Intl.DisplayNames(locale, { type: 'language' }).of(language) ?? language
  return name.charAt(0).toLocaleUpperCase(locale) + name.slice(1)
}

/** Only text that was received. The server applies the same rule. */
export const isTranslatable = (message: ChatMessage) =>
  !message.fromMe &&
  message.type === 'text' &&
  !message.deletedAt &&
  !message.interactive &&
  !!message.text?.trim()

export type TranslationStart = Pick<MessageDTO, 'orderAt' | 'id'>
export const isBeforeStart = (message: TranslationStart, start: TranslationStart) =>
  (message.orderAt.localeCompare(start.orderAt) || message.id.localeCompare(start.id)) < 0

/** The first of the latest messages to translate, of those before `end` when it is given. */
export function translationStart(
  messages: readonly ChatMessage[],
  end?: TranslationStart,
): TranslationStart | undefined {
  const [first] = messages
    .filter((message) => isTranslatable(message) && (!end || isBeforeStart(message, end)))
    .slice(-translationBatch)
  return first && { orderAt: first.orderAt, id: first.id }
}
