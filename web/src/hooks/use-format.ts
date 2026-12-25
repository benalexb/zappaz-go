import { useTranslation } from 'react-i18next'
import { type Format, formatFor } from '@/i18n/format'
import type { Locale } from '@/i18n/locales'

/** Dates, numbers, sorting and search in the active language. */
export function useFormat(): Format {
  const { i18n } = useTranslation()
  return formatFor(i18n.language as Locale)
}
