import { createInstance } from 'i18next'
import { initReactI18next } from 'react-i18next'
import type { Labels } from 'react-phone-number-input'
import { setZodLocale } from '@/configure-zod'
import type en from '@/locales/en'
import { formatFor } from './format'
import type { Locale } from './locales'

/** Everything one language needs. `src/locales/<locale>/index.ts` exports it as one chunk. */
export interface LocaleBundle {
  catalog: (typeof en)['catalog']
  countries: Labels
}

const bundles: Record<Locale, () => Promise<{ default: LocaleBundle }>> = {
  en: () => import('@/locales/en'),
  'pt-BR': () => import('@/locales/pt-BR'),
  es: () => import('@/locales/es'),
}

export const i18n = createInstance()
// No fallback language: only the active one is loaded, and a test keeps the catalogs equal.
void i18n.use(initReactI18next).init({
  resources: {},
  defaultNS: 'common',
  fallbackLng: false,
  initAsync: false,
  interpolation: { escapeValue: false }, // React escapes the text.
  react: { useSuspense: false },
})

// {{count, number}} in a message follows the same rules as the rest of the interface.
i18n.services.formatter?.add('number', (value, language, options) =>
  formatFor(language as Locale).number(value, options),
)

/**
 * Translates outside React: atoms, services and Zod messages. Call it when the text is needed.
 * At module level it would run before a language is loaded. In components use `useTranslation`,
 * so that the text follows a language change.
 */
export const t = i18n.t

export const currentLocale = () => i18n.language as Locale

export function activateLocale(locale: Locale, bundle: LocaleBundle) {
  for (const [namespace, messages] of Object.entries(bundle.catalog))
    i18n.addResourceBundle(locale, namespace, messages)
  i18n.addResourceBundle(locale, 'countries', bundle.countries)
  setZodLocale(locale)
  if (typeof document !== 'undefined') document.documentElement.lang = locale
  // Synchronous, because the messages are already in memory.
  void i18n.changeLanguage(locale)
}

export async function loadLocale(locale: Locale) {
  return (await bundles[locale]()).default
}
