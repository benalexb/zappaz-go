import { expect, test } from 'bun:test'
import { locales } from '../../src/i18n/locales.ts'
import { emojiData } from '../../src/lib/chat/emoji-data.ts'
import { emojiQuery, indexEmojis, searchEmojis } from '../../src/lib/chat/emoji-search.ts'
import { emojiShortcuts } from '../../src/lib/chat/emoji-shortcuts.ts'

const english = await emojiData.en()
const names = locales.map(({ id }) => id)
const indexes = Object.fromEntries(
  await Promise.all(names.map(async (locale) => [locale, indexEmojis(await emojiData[locale](), english)] as const)),
)
const find = (locale: string, query: string) => searchEmojis(indexes[locale], query, 20)
const first = (locale: string, query: string) => find(locale, query)[0]?.emoji.replaceAll('\uFE0F', '')

const query = (text: string) => emojiQuery(text, text.length)

test('a colon and two characters start a search at the caret', () => {
  expect(query(':sm')).toEqual({ start: 0, query: 'sm' })
  expect(query('Oi :cora')).toEqual({ start: 3, query: 'cora' })
  expect(query('linha\n:ok')).toEqual({ start: 6, query: 'ok' })
  expect(query('(:ok')).toEqual({ start: 1, query: 'ok' })
  expect(query('😀:ok')).toEqual({ start: 2, query: 'ok' })
  expect(query(':coração')).toEqual({ start: 0, query: 'coração' })
  expect(query(':coração'.normalize('NFD'))?.start).toBe(0)
  expect(query(':heart_eyes')?.query).toBe('heart_eyes')
  expect(query(':+1')?.query).toBe('+1')
  expect(query(':-1')?.query).toBe('-1')
  // ❤️ and 1️⃣ end in a combining mark.
  expect(query('❤️:ok')).toEqual({ start: 2, query: 'ok' })
  expect(query('1️⃣:ok')).toEqual({ start: 3, query: 'ok' })
  expect(emojiQuery('Oi :ok depois', 6)).toEqual({ start: 3, query: 'ok' })
})

test('times, links, smileys and a colon inside a word do not start a search', () => {
  for (const text of ['', ':', ':s', ':)', ':D', ':P', ':-)', ':-D', ':-P', ":'(", ': ok', 'nota:ok', '10:30', 'às 10:30', 'https://ok', 'C:/ok', '/:id', '::ok', ':ok ', ':ok!', ':tada:', `:${'a'.repeat(43)}`])
    expect([text, query(text)]).toEqual([text, null])
  // The combining accent belongs to the word before the colon.
  expect(query('café:ok'.normalize('NFD'))).toBeNull()
})

test('every known shortcut gives its emoji first, in every language', () => {
  const wrong = names.flatMap((locale) =>
    emojiShortcuts.flatMap(([emoji, ...shortcuts]) =>
      shortcuts
        .filter((name) => first(locale, name) !== emoji.replaceAll('\uFE0F', '') || !find(locale, name)[0].exact)
        .map((name) => `${locale} ${name}`),
    ),
  )
  expect(wrong).toEqual([])
  const all = emojiShortcuts.flatMap(([, ...shortcuts]) => shortcuts)
  expect(new Set(all).size).toBe(all.length)
  // One that the data does not have would only lose its place in the order.
  for (const [emoji] of emojiShortcuts)
    expect(indexes.en.some((item) => item.emoji.replaceAll('\uFE0F', '') === emoji.replaceAll('\uFE0F', ''))).toBe(true)
})

test('names work in the language of the interface, without case or accents', () => {
  expect(names.length).toBe(3)
  for (const text of ['coração', 'CORACAO', 'cora']) expect(first('pt-BR', text)).toBe('❤')
  expect(first('pt-BR', 'fogo')).toBe('🔥')
  expect(first('es', 'corazon')).toBe('❤')
  expect(first('es', 'fuego')).toBe('🔥')
  expect(first('en', 'fire')).toBe('🔥')
  expect(find('en', 'fogo')).toEqual([])
  // The labels are in the language of the interface, also when the English name matched.
  expect(find('pt-BR', 'joy')[0].label).toBe('rosto chorando de rir')
})

test('accents decide between two names, and a number is not a name', () => {
  expect(first('pt-BR', 'coco')).toBe('🥥')
  expect(first('pt-BR', 'cocô')).toBe('💩')
  for (const locale of names) {
    for (const number of ['50', '30', '12', '1234']) expect(find(locale, number)).toEqual([])
    expect(find(locale, '100').map(({ emoji }) => emoji)).toEqual(['💯'])
  }
})

test('a name can be written with underscores, hyphens or together', () => {
  for (const text of ['red_heart', 'red-heart', 'redheart', 'Red_Heart']) expect(first('en', text)).toBe('❤')
  expect(first('en', 'brazil')).toBe('🇧🇷')
  expect(first('en', '+1')).toBe('👍')
  expect(first('en', '-1')).toBe('👎')
  expect(find('en', '--')).toEqual([])
})

test('only a whole name is exact, and the list has a limit', () => {
  expect(find('en', 'tad')[0]).toMatchObject({ emoji: '🎉', exact: false })
  expect(find('en', 'tada')[0]).toMatchObject({ emoji: '🎉', exact: true })
  expect(find('en', 'zzzz')).toEqual([])
  expect(searchEmojis(indexes.en, 'fa', 20)).toHaveLength(20)
  const ids = find('en', 'heart').map(({ id }) => id)
  expect(new Set(ids).size).toBe(ids.length)
})
