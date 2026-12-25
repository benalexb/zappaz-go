// Each language is named in itself, so people can find theirs whatever the UI shows now.
export const locales = [
  { id: 'en', name: 'English' },
  { id: 'pt-BR', name: 'Português (Brasil)' },
  { id: 'es', name: 'Español' },
] as const

export type Locale = (typeof locales)[number]['id']

// public/offline.js reads the same key and applies the same rules as resolveLocale.
export const localeStorageKey = 'zappaz-locale'

export function resolveLocale(saved: string | null, preferred: readonly string[]): Locale {
  const choice = locales.find((locale) => locale.id === saved)
  if (choice) return choice.id
  for (const tag of preferred) {
    const language = tag.toLowerCase().split('-')[0]
    const match = locales.find((locale) => locale.id.split('-')[0] === language)
    if (match) return match.id
  }
  return 'en'
}
