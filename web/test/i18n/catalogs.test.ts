import { expect, test } from 'bun:test'
import { readdirSync } from 'node:fs'
import { locales } from '../../src/i18n/locales'
import en from '../../src/locales/en'
import es from '../../src/locales/es'
import ptBR from '../../src/locales/pt-BR'
import { catalogProblems } from '../support/catalogs'

const bundles = { en, 'pt-BR': ptBR, es }

test.each(locales.map((locale) => locale.id))('%s has the keys and variables of the English catalog', (locale) => {
  expect(catalogProblems(en.catalog, bundles[locale].catalog)).toEqual([])
})

test.each(locales.map((locale) => locale.id))('%s loads every one of its files', (locale) => {
  const files = readdirSync(`src/locales/${locale}`).filter((name) => name.endsWith('.json'))
  expect(files.map((name) => name.replace('.json', '')).sort()).toEqual(Object.keys(bundles[locale].catalog).sort())
})

test('the comparison reports each kind of difference', () => {
  const english = { a: { b: 'Hi {{name}}' }, c: 'x', d: '<b>x</b>', n_one: '{{count}} chat', n_other: '{{count}} chats' }
  const plural = { n_one: '{{count}} conversa', n_many: '{{count}} de conversas', n_other: '{{count}} conversas' }
  expect(catalogProblems(english, { ...english, ...plural, n_one: 'Uma conversa' })).toEqual([])
  expect(catalogProblems(english, { a: { b: 'Oi {{nome}}' }, d: 'x', e: 'x', f: ' ', n_one: 'x', n_many: 'x' })).toEqual([
    'a.b: other variables', 'd: other tags', 'e: not in English', 'f: empty', 'f: not in English', 'n_many: other variables',
    'c: missing', 'n_other: missing', 'n: no _other',
  ])
})
