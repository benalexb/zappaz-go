import type { Locale } from './locales'

type DateValue = Date | string | number

// Plain `es` formats as in Spain. The Spanish here is Latin American: 1,234.5, not 1234,5.
const formatTags: Record<Locale, string> = { en: 'en', 'pt-BR': 'pt-BR', es: 'es-419' }

function createFormat(language: Locale) {
  const locale = formatTags[language]
  const collator = new Intl.Collator(locale)
  const number = (value: number, options?: Intl.NumberFormatOptions) =>
    new Intl.NumberFormat(locale, options).format(value)
  return {
    date: (value: DateValue, options?: Intl.DateTimeFormatOptions) =>
      new Date(value).toLocaleDateString(locale, options),
    time: (value: DateValue, options?: Intl.DateTimeFormatOptions) =>
      new Date(value).toLocaleTimeString(locale, options),
    dateTime: (value: DateValue, options?: Intl.DateTimeFormatOptions) =>
      new Date(value).toLocaleString(locale, options),
    number,
    /** Decimal units, as WhatsApp shows them. */
    fileSize: (bytes: number) => {
      if (bytes < 1000) return `${number(bytes)} B`
      const [value, unit] = bytes < 1_000_000 ? [bytes / 1000, 'kB'] : [bytes / 1_000_000, 'MB']
      return `${number(value, { maximumFractionDigits: 1 })} ${unit}`
    },
    /** For `Array.prototype.sort` on text that a person reads. */
    compare: (a: string, b: string) => collator.compare(a, b),
    /** Case-insensitive search. An empty query matches everything. */
    matches: (text: string, query: string) =>
      text.toLocaleLowerCase(locale).includes(query.trim().toLocaleLowerCase(locale)),
  }
}

export type Format = ReturnType<typeof createFormat>

const formats = new Map<Locale, Format>()

/** Outside React, pass `currentLocale()`. In components use `useFormat`. */
export function formatFor(locale: Locale): Format {
  let format = formats.get(locale)
  if (!format) {
    format = createFormat(locale)
    formats.set(locale, format)
  }
  return format
}
