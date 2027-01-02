import type { EmojiData } from 'emoji-picker-react/primitives'
import type { Locale } from '@/i18n/locales'

/** The names of the emojis in each language, each in its own chunk. */
export const emojiData: Record<Locale, () => Promise<EmojiData>> = {
  en: () => import('emoji-picker-react/data/emojis-en').then((module) => module.default),
  'pt-BR': () => import('emoji-picker-react/data/emojis-pt').then((module) => module.default),
  es: () => import('emoji-picker-react/data/emojis-es').then((module) => module.default),
}
