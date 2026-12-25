import { parseWhatsAppText, type WhatsAppTextPart } from '@shared/whatsapp-format'
import type { TFunction } from 'i18next'
import { DateTime } from 'luxon'
import type { Locale } from '@/i18n/locales'
import type { LibraryEntry } from './schemas'

export function libraryLinks(entry: LibraryEntry): string[] {
  const links = new Set<string>()
  function visit(parts: WhatsAppTextPart[]) {
    for (const part of parts) {
      if (part.kind === 'link') links.add(part.href)
      else if ('children' in part) visit(part.children)
    }
  }
  if (entry.message.linkPreview) visit(parseWhatsAppText(entry.message.linkPreview.url))
  visit(parseWhatsAppText(entry.message.text ?? ''))
  return [...links]
}

export function groupLibraryEntries(
  entries: LibraryEntry[],
  allChats: boolean,
  t: TFunction<'chat'>,
  locale: Locale,
  now = DateTime.now(),
) {
  const groups = new Map<string, { label: string; entries: LibraryEntry[] }>()
  for (const entry of entries) {
    const date = DateTime.fromISO(entry.message.orderAt)
    let key = date.toFormat('yyyy-MM')
    let label = date.setLocale(locale).toFormat('LLLL yyyy')
    if (date.hasSame(now, 'month')) label = t('library.groups.month')
    if (allChats) {
      if (date.hasSame(now, 'day')) {
        key = 'today'
        label = t('library.groups.today')
      } else if (date.hasSame(now.minus({ days: 1 }), 'day')) {
        key = 'yesterday'
        label = t('library.groups.yesterday')
      } else if (date >= now.startOf('week')) {
        key = 'week'
        label = t('library.groups.week')
      } else if (date >= now.startOf('week').minus({ weeks: 1 })) {
        key = 'last-week'
        label = t('library.groups.lastWeek')
      }
    }
    const group = groups.get(key)
    if (group) group.entries.push(entry)
    else groups.set(key, { label, entries: [entry] })
  }
  return [...groups.entries()].map(([key, group]) => ({ key, ...group }))
}
