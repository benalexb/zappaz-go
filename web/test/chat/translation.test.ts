import { expect, test } from 'bun:test'
import { fileURLToPath } from 'node:url'
import {
  commonLanguages,
  isTranslatable,
  hasWords,
  isAnotherText,
  languageInText,
  languageName,
  translationBatch,
  translationStart,
} from '../../src/lib/chat/translation'
import type { ChatMessage } from '../../src/lib/chat/types'
import { mockConversations, mockMessage } from './mock-data'

const chat = mockConversations[0].id
const at = (value: number, overrides: Partial<ChatMessage> = {}) => ({
  ...mockMessage(value, chat),
  orderAt: new Date(Date.UTC(2026, 9, 31, 12, 0, value)).toISOString(),
  ...overrides,
})

test('every language of the list has a name of its own in each interface language', () => {
  for (const locale of ['en', 'pt-BR', 'es']) {
    const names = commonLanguages.map((language) => languageName(language, locale))
    expect(names.filter((name, index) => name === commonLanguages[index])).toEqual([])
    expect(new Set(names).size).toBe(commonLanguages.length)
  }
  expect(languageName('es', 'pt-BR')).toBe('Espanhol')
  expect(languageName('es', 'es')).toBe('Español')
  // In a sentence, only English writes them with a capital.
  expect(['pt-BR', 'es', 'en'].map((locale) => languageInText('es-PY', locale))).toEqual(['espanhol (Paraguai)', 'español (Paraguay)', 'Spanish (Paraguay)'])
})

test('the words of a person stay as they are', () => {
  for (const words of ['paraguayan spanish', 'not a language tag!', 'xx'])
    expect(languageName(words, 'en')).toBe(words)
})

test('a draft with words is one that the server looks at', () => {
  for (const text of ['Oi', 'Привет', '你好', 'سلام', 'https://example.com请看', 'https://example.com"hola"', 'https://münchen.example', '@551199 oi', '👍 a'])
    expect([text, hasWords(text)]).toEqual([text, true])
  for (const text of ['', '👍 123', 'https://example.com/a?b=c#d', 'HTTP://EXAMPLE.COM', '@5511999999999', '(https://example.com/a_(b))'])
    expect([text, hasWords(text)]).toEqual([text, false])
})

test('a text with less than a third of the words is another text', () => {
  const translation = 'Hola, tu pedido salió hoy'
  for (const text of [translation, 'Hola, tu pedido salió ayer', 'hola tu pedido', 'Hola, tu pedido salió hoy por la mañana. Llega el jueves', `${translation} 👍`])
    expect([text, isAnotherText(translation, text)]).toEqual([text, false])
  for (const text of ['H', 'Hola, ', 'Hola, o preço é vinte reais', `${translation}. O preço é vinte reais e a entrega demora mais dois dias úteis, está bem?`])
    expect([text, isAnotherText(translation, text)]).toEqual([text, true])
  // Without spaces between the words.
  expect(isAnotherText('您的订单今天早上发货了', '您的订单今天发货了')).toBe(false)
  expect(isAnotherText('您的订单今天早上发货了', '价格是二十元')).toBe(true)
})

test('only received text is translated', () => {
  const message = mockMessage(1, chat)
  expect(isTranslatable(message)).toBe(true)
  const others: Partial<ChatMessage>[] = [
    { fromMe: true },
    { type: 'image' },
    { deletedAt: message.sentAt },
    { text: null },
    { text: ' \n' },
    { interactive: {} as ChatMessage['interactive'] },
  ]
  for (const other of others) expect(isTranslatable({ ...message, ...other })).toBe(false)
  // A voice message counts as soon as it has a text, also one that this person sent.
  const voice = { ...message, type: 'audio' as const }
  expect([voice, { ...voice, fromMe: true }].map(isTranslatable)).toEqual([true, true])
  expect([{ ...voice, text: null }, { ...voice, text: '' }, { ...voice, deletedAt: message.sentAt }].map(isTranslatable)).toEqual([false, false, false])
})

test('a translation starts at the latest messages and goes back one batch at a time', () => {
  // Every third message was sent, and does not count.
  const messages = Array.from({ length: 75 }, (_, index) => at(index, { fromMe: index % 3 === 2 }))
  const first = translationStart(messages)
  expect(first?.id).toBe(messages[45].id)
  const second = translationStart(messages, first)
  expect(second?.id).toBe(messages[15].id)
  const third = translationStart(messages, second)
  expect(third?.id).toBe(messages[0].id)
  expect(translationStart(messages, third)).toBeUndefined()
  expect(messages.slice(45).filter(isTranslatable)).toHaveLength(translationBatch)
  expect(translationStart([])).toBeUndefined()
})

test('messages of the same moment are told apart by their id', () => {
  const messages = [1, 2, 3].map((value) => at(value, { orderAt: '2026-10-31T12:00:00.000Z' }))
  expect(translationStart(messages, messages[2])?.id).toBe(messages[0].id)
  expect(translationStart(messages, messages[0])).toBeUndefined()
})

test('the open chat asks for its translations, once for each text', async () => {
  const root = fileURLToPath(new URL('../../', import.meta.url))
  const child = Bun.spawn(
    [
      process.execPath,
      '--no-env-file',
      '--tsconfig-override',
      `${root}tsconfig.app.json`,
      `${root}test/chat/translation-atoms-fixture.ts`,
    ],
    { cwd: root, env: { PATH: Bun.env.PATH, NODE_ENV: 'test' }, stdout: 'pipe', stderr: 'pipe' },
  )
  const [stdout, stderr, exitCode] = await Promise.all([
    new Response(child.stdout).text(),
    new Response(child.stderr).text(),
    child.exited,
  ])
  expect({ exitCode, stderr: exitCode ? stderr : '' }).toEqual({ exitCode: 0, stderr: '' })
  expect(stdout.trim().split('\n')).toHaveLength(25)
}, 30000)
