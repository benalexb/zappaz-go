import { atomFamily } from 'jotai-family'
import { atomWithQuery } from 'jotai-tanstack-query'
import type { Locale } from '@/i18n/locales'
import { emojiData } from '@/lib/chat/emoji-data'
import { indexEmojis } from '@/lib/chat/emoji-search'

/** The emojis to search by name. Reading it loads the names in that language and in English. */
export const emojiIndexAtom = atomFamily((locale: Locale) =>
  atomWithQuery(() => ({
    queryKey: ['emoji', locale],
    queryFn: async () => {
      const [data, english] = await Promise.all([emojiData[locale](), emojiData.en()])
      return indexEmojis(data, english)
    },
    // The list holds Enter while the names load, and it has its own button to try again.
    retry: false,
    staleTime: 'static' as const,
    // The files of the app can come from the service worker, also without a network.
    networkMode: 'always' as const,
  })),
)
