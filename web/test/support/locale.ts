import { activateLocale, i18n } from '../../src/i18n'
import type { Locale } from '../../src/i18n/locales'
import en from '../../src/locales/en'
import es from '../../src/locales/es'
import ptBR from '../../src/locales/pt-BR'

const bundles = { en, 'pt-BR': ptBR, es }

/** Runs a check in another language. The rest of the test process stays in Portuguese. */
export function inLocale<T>(locale: Locale, run: () => T): T {
  const previous = i18n.language as Locale
  activateLocale(locale, bundles[locale])
  try {
    return run()
  } finally {
    activateLocale(previous, bundles[previous])
  }
}
