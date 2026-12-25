import { afterEach, expect, test } from 'bun:test'
import { z } from 'zod'
import { passwordSchema, profileSchema } from '../../src/components/account/form-schemas'
import { activateLocale, i18n, loadLocale, t } from '../../src/i18n'
import { type Locale, locales, resolveLocale } from '../../src/i18n/locales'

const use = async (locale: Locale) => activateLocale(locale, await loadLocale(locale))
afterEach(() => use('pt-BR'))

const cases: [string | null, string[], Locale][] = [
  ['es', ['pt-BR'], 'es'],
  ['en', ['pt-BR', 'es'], 'en'],
  [null, ['pt-BR'], 'pt-BR'],
  [null, ['pt'], 'pt-BR'],
  [null, ['pt-PT', 'en'], 'pt-BR'],
  [null, ['PT-pt'], 'pt-BR'],
  [null, ['es-419', 'en'], 'es'],
  [null, ['es-MX'], 'es'],
  [null, ['en-GB', 'pt-BR'], 'en'],
  [null, ['fr-FR', 'de', 'es-AR', 'en'], 'es'],
  [null, ['fr', 'ja'], 'en'],
  // "est" is Estonian, not Spanish.
  [null, ['est', 'eng'], 'en'],
  [null, [], 'en'],
  // A saved value the app does not know is ignored.
  ['fr', ['es'], 'es'],
  ['pt', ['es'], 'es'],
  ['', ['pt-BR'], 'pt-BR'],
  ['toString', ['constructor', 'es'], 'es'],
]

test.each(cases)('saved %p with browser languages %p gives %s', (saved, preferred, expected) => {
  expect(resolveLocale(saved, preferred)).toBe(expected)
})

test('the offline page chooses the same language as the app, also when storage is blocked', async () => {
  const run = new Function('localStorage', 'navigator', 'document', await Bun.file('public/offline.js').text())
  const page = await Bun.file('public/offline.html').text()
  const offline = (getItem: () => string | null, languages: string[]) => {
    const document = { documentElement: { lang: 'en' }, title: '' }
    run({ getItem }, { languages }, document)
    expect(document.title).toEndWith(' · Zappaz')
    return document.documentElement.lang
  }
  for (const [saved, preferred, expected] of cases) {
    expect({ saved, preferred, locale: offline(() => saved, preferred) }).toEqual({ saved, preferred, locale: expected })
    const blocked = offline(() => { throw new Error('blocked') }, preferred)
    expect({ preferred, blocked }).toEqual({ preferred, blocked: resolveLocale(null, preferred) })
  }
  for (const { id } of locales) {
    expect(page).toContain(`<main lang="${id}">`)
    expect(page).toContain(`html[lang="${id}"] main:not([lang="${id}"])`)
  }
})

test('schemas answer in the language that is active when they validate', async () => {
  const plain = z.string().max(3)
  const messages = () => [
    profileSchema.shape.firstName.safeParse('').error?.issues[0].message,
    profileSchema.shape.firstName.safeParse('x'.repeat(101)).error?.issues[0].message,
    passwordSchema.safeParse({ currentPassword: 'a', password: '12345678', confirmPassword: 'b' }).error?.issues[0].message,
    // No message of its own, so it comes from Zod.
    plain.safeParse('long').error?.issues[0].message.split(' ')[0],
  ]
  expect(messages()).toEqual(['Informe seu nome.', 'Use no máximo 100 caracteres.', 'As senhas não coincidem.', 'Grande'])
  await use('en')
  expect(messages()).toEqual(['Enter your first name.', 'Use at most 100 characters.', 'The passwords do not match.', 'Too'])
  await use('es')
  expect(messages()).toEqual(['Ingresa tu nombre.', 'Usa como máximo 100 caracteres.', 'Las contraseñas no coinciden.', 'Demasiado'])
})

test('a count of zero can have its own form, and millions fall back to the plural', async () => {
  const forms = { chats_zero: '0 conversas', chats_one: '{{count}} conversa', chats_other: '{{count}} conversas' }
  i18n.addResourceBundle('pt-BR', 'plural-test', forms)
  const count = i18n.getFixedT('pt-BR', 'plural-test') as unknown as (key: string, options: { count: number }) => string
  expect([0, 1, 2, 1_000_000].map((value) => count('chats', { count: value }))).toEqual([
    '0 conversas', '1 conversa', '2 conversas', '1000000 conversas',
  ])
  i18n.removeResourceBundle('pt-BR', 'plural-test')
})

test('a number inside a message is formatted like every other number', () => {
  for (const [locale, expected] of [['en', '1,234,567.5'], ['pt-BR', '1.234.567,5'], ['es', '1,234,567.5']] as const)
    expect(i18n.services.interpolator.interpolate('{{count, number}}', { count: 1234567.5 }, locale, {})).toBe(expected)
})

test('text outside React follows the active language', async () => {
  expect(t('common:language.notRead')).toBe('O navegador não permitiu ler sua preferência de idioma.')
  await use('es')
  expect(t('common:language.notRead')).toBe('El navegador no permitió leer tu preferencia de idioma.')
})
