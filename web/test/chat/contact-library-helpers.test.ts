import { describe, expect, test } from 'bun:test'
import { DateTime } from 'luxon'
import { i18n } from '../../src/i18n'
import type { Locale } from '../../src/i18n/locales'
import { groupLibraryEntries, libraryLinks } from '../../src/lib/chat/library.ts'
import type { LibraryEntry } from '../../src/lib/chat/schemas.ts'
import { inLocale } from '../support/locale'
import { mockConversations, mockMessage } from './mock-data.ts'

const conversation = mockConversations[0]
const entry = (id: number, orderAt: string): LibraryEntry => ({
  message: mockMessage(id, conversation.id, { orderAt }),
  conversation: {
    id: conversation.id,
    sessionId: conversation.sessionId,
    displayName: conversation.displayName,
    avatarUrl: null,
  },
})
const groups = (entries: LibraryEntry[], allChats: boolean, locale: Locale = 'pt-BR') =>
  inLocale(locale, () => groupLibraryEntries(entries, allChats, i18n.getFixedT(null, 'chat'), locale, now))
const now = DateTime.fromISO('2026-11-11T12:00:00', { zone: 'local' })

describe('library presentation helpers', () => {
  test('groups contact library by month while preserving order and entries', () => {
    const items = [
      entry(1, '2026-11-11T10:00:00Z'),
      entry(2, '2026-11-03T10:00:00Z'),
      entry(3, '2026-10-01T10:00:00Z'),
    ]
    const contact = groups(items, false)
    expect(contact.map(({ key, label }) => ({ key, label }))).toEqual([
      { key: '2026-11', label: 'Este mês' },
      { key: '2026-10', label: 'outubro 2026' },
    ])
    expect(contact[0].entries).toEqual(items.slice(0, 2))
    expect(contact[1].entries).toEqual(items.slice(2))
    expect(groups([], false)).toEqual([])
  })
  test('groups session library by day, week and prior month', () => {
    const items = ['2026-11-11', '2026-11-10', '2026-11-09', '2026-11-05', '2026-10-01'].map(
      (date, index) => entry(index + 10, `${date}T12:00:00Z`),
    )
    const labels = (locale: Locale) => groups(items, true, locale).map((group) => group.label)
    expect(labels('pt-BR')).toEqual(['Hoje', 'Ontem', 'Esta semana', 'Semana passada', 'outubro 2026'])
    expect(labels('en')).toEqual(['Today', 'Yesterday', 'This week', 'Last week', 'October 2026'])
    expect(labels('es')).toEqual(['Hoy', 'Ayer', 'Esta semana', 'Semana pasada', 'octubre 2026'])
  })
  test('extracts unique safe links recursively from message formatting and preview', () => {
    const item = entry(30, '2026-11-11T12:00:00Z')
    item.message.text =
      '*https://example.com/a* https://example.com/a https://user:secret@example.com/ javascript:alert(1) https://example.org/end.'
    item.message.linkPreview = {
      url: 'https://example.com/a',
      title: null,
      description: null,
      thumbnail: null,
    }
    expect(libraryLinks(item)).toEqual(['https://example.com/a', 'https://example.org/end'])
  })
})
