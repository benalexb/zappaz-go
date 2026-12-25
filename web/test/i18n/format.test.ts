import { expect, test } from 'bun:test'
import { formatFor } from '../../src/i18n/format'

const [en, pt, es] = [formatFor('en'), formatFor('pt-BR'), formatFor('es')]
const date = new Date(2026, 11, 5, 14, 3, 9)
// Intl separates "2:03" and "PM" with a narrow space in some versions.
const plain = (text: string) => text.replace(/\s/g, ' ')

test('dates and times follow the language', () => {
  const short = { dateStyle: 'short', timeStyle: 'short' } as const
  expect([en, pt, es].map((format) => plain(format.dateTime(date, short)))).toEqual([
    '12/5/26, 2:03 PM', '05/12/2026, 14:03', '5/12/26, 2:03 p.m.',
  ])
  const day = { day: '2-digit', month: '2-digit' } as const
  expect([en, pt, es].map((format) => format.date(date.toISOString(), day))).toEqual(['12/05', '05/12', '5/12'])
  expect(pt.time(date.getTime(), { hour: '2-digit', minute: '2-digit' })).toBe('14:03')
  // What the screens that still say 'pt-BR' print today.
  expect(pt.dateTime(date)).toBe(date.toLocaleString('pt-BR'))
})

test('numbers and file sizes follow the language', () => {
  // Spanish as in Latin America, not as in Spain.
  expect([en, pt, es].map((format) => format.number(1234567.5))).toEqual(['1,234,567.5', '1.234.567,5', '1,234,567.5'])
  expect([en, pt, es].map((format) => format.fileSize(1_550_000))).toEqual(['1.6 MB', '1,6 MB', '1.6 MB'])
  expect([0, 999, 1000, 999_999, 1_000_000].map(pt.fileSize)).toEqual(['0 B', '999 B', '1 kB', '1.000 kB', '1 MB'])
})

test('sorting and search follow the language', () => {
  expect(['Zé', 'ana', 'Élcio', 'Bia'].sort(pt.compare)).toEqual(['ana', 'Bia', 'Élcio', 'Zé'])
  expect(['ñu', 'oso', 'nube'].sort(es.compare)).toEqual(['nube', 'ñu', 'oso'])
  expect(pt.matches('Ação Rápida', ' AÇÃO ')).toBe(true)
  expect(pt.matches('Ação', 'x')).toBe(false)
  expect(pt.matches('Ação', ' ')).toBe(true)
})
