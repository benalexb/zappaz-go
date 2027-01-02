import type { EmojiData } from 'emoji-picker-react/primitives'
import { emojiShortcuts } from './emoji-shortcuts'
import { searchText } from './search-text'

export interface EmojiOption {
  id: string
  emoji: string
  /** The name to show, in the language of the interface. */
  label: string
}
interface IndexedEmoji extends EmojiOption {
  /** The names to search: first those of the language of the interface, then the English ones. */
  names: EmojiNames[]
  shortcuts: string[]
  /** The place among the most used emojis, or `Infinity`. */
  place: number
}
interface EmojiNames {
  full: string
  /** The words of the full name, which say more about the emoji than its other keywords. */
  words: string[]
  keywords: string[]
  /** The keywords with their accents. */
  spellings: string[]
}
export type EmojiIndex = readonly IndexedEmoji[]

/**
 * The `:name` that ends at the caret. Times, links, `:D` and `:-)` do not start one. U+FE0F and
 * U+20E3 end an emoji such as ❤️, and unlike other marks they can stand before it.
 */
export function emojiQuery(text: string, caret: number): { start: number; query: string } | null {
  const query =
    /(?:^|[^\p{L}\p{M}\p{N}:/]|[\uFE0F\u20E3]):((?:[\p{L}\p{N}][\p{L}\p{M}\p{N}_-]|[+-]1)[\p{L}\p{M}\p{N}_-]{0,40})$/u.exec(
      text.slice(0, caret),
    )?.[1]
  return query === undefined ? null : { start: caret - query.length - 1, query }
}

/** `red_heart`, `red-heart` and `Red heart` are the same name. The sign of `+1` and `-1` counts. */
const nameKey = (name: string) => searchText(name).replace(/(?!^[+-]\d)[^\p{L}\p{N}]+/gu, '')
const spelling = (name: string) => name.normalize('NFC').toLowerCase()

function emojiNames(names: readonly string[]): EmojiNames {
  const full = names.at(-1) ?? ''
  return {
    full: nameKey(full),
    words: searchText(full)
      .split(/[^\p{L}\p{N}]+/u)
      .filter(Boolean),
    keywords: names.map(nameKey),
    spellings: names.map(spelling),
  }
}

// Some sources write U+FE0F, which asks for the colored form, where others leave it out.
const plain = (emoji: string) => emoji.replaceAll('\uFE0F', '')
const places = new Map(emojiShortcuts.map(([emoji], place) => [plain(emoji), place]))

/** `data` is in the language of the interface. Both have the same emojis. */
export function indexEmojis(data: EmojiData, english: EmojiData): EmojiIndex {
  const inEnglish = new Map(
    Object.values(english.emojis)
      .flat()
      .map(({ u, n }) => [u, n]),
  )
  return Object.values(data.emojis)
    .flat()
    .map(({ u, n }) => {
      const emoji = String.fromCodePoint(...u.split('-').map((code) => Number.parseInt(code, 16)))
      const place = places.get(plain(emoji))
      const [, ...shortcuts] = place === undefined ? [] : emojiShortcuts[place]
      return {
        id: u,
        emoji,
        label: n.at(-1) ?? '',
        names: [n, inEnglish.get(u) ?? []].map(emojiNames),
        shortcuts: shortcuts.map(nameKey),
        place: place ?? Number.POSITIVE_INFINITY,
      }
    })
}

// The lower, the better. Below `partial`, the query is a whole name.
const partial = 4
function rank({ names, shortcuts }: IndexedEmoji, query: string, typed: string): number | null {
  if (shortcuts.includes(query)) return 0
  // A number after a colon, as in `Total :50`, is hardly ever a clock or a keycap. `:100:` is known.
  if (/^\d+$/.test(query)) return null
  let best = shortcuts.some((name) => name.startsWith(query)) ? partial : Number.POSITIVE_INFINITY
  for (const [language, { full, words, keywords, spellings }] of names.entries()) {
    const level =
      full === query
        ? 1
        : keywords.includes(query)
          ? words.includes(query)
            ? 2
            : 3
          : full.startsWith(query) || words.some((word) => word.startsWith(query))
            ? partial
            : keywords.some((keyword) => keyword.startsWith(query))
              ? partial + 1
              : Number.POSITIVE_INFINITY
    // A name in the language of the interface comes before the same kind of name in English.
    // The accents decide between whole names: in Portuguese, "coco" is a coconut and "cocô" is not.
    const accents = level < partial && !spellings.includes(typed) ? 0.25 : 0
    best = Math.min(best, level + language / 2 + accents)
  }
  return best === Number.POSITIVE_INFINITY ? null : best
}

/** The best matches first. `exact` is true when the query is a whole name of the emoji. */
export function searchEmojis(index: EmojiIndex, query: string, limit: number) {
  const key = nameKey(query)
  if (!key) return []
  return index
    .flatMap((item) => {
      const level = rank(item, key, spelling(query))
      return level === null ? [] : [{ item, level }]
    })
    .sort((a, b) =>
      a.level !== b.level
        ? a.level - b.level
        : a.item.place !== b.item.place
          ? a.item.place - b.item.place
          : // The plain emoji has the shortest name: "cat" comes before "cat with wry smile".
            a.item.label.length - b.item.label.length,
    )
    .slice(0, limit)
    .map(({ item: { id, emoji, label }, level }) => ({ id, emoji, label, exact: level < partial }))
}
