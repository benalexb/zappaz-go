import { toast } from 'sonner'
import { activateLocale, loadLocale, t } from '.'
import { localeStorageKey, resolveLocale } from './locales'

// Runs before the first render, so the interface never shows another language first.
export async function startI18n() {
  let saved: string | null = null
  let blocked = false
  try {
    saved = localStorage.getItem(localeStorageKey)
  } catch {
    blocked = true
  }
  const locale = resolveLocale(saved, navigator.languages)
  activateLocale(locale, await loadLocale(locale))
  if (blocked) toast.error(t('language.notRead'))
}
