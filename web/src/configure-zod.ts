import { z } from 'zod'
import en from 'zod/v4/locales/en.js'
import es from 'zod/v4/locales/es.js'
import ptBR from 'zod/v4/locales/pt-BR.js'
import type { Locale } from '@/i18n/locales'

// Run before schema modules are imported: the SPA's CSP intentionally forbids eval/JIT.
z.config({ jitless: true })

const messages = { en, es, 'pt-BR': ptBR } satisfies Record<Locale, unknown>

/** Language of Zod's own messages, the ones a schema does not replace. */
export function setZodLocale(locale: Locale) {
  z.config(messages[locale]())
}
