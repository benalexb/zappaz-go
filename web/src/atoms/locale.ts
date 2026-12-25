import { atom } from 'jotai'
import { toast } from 'sonner'
import { activateLocale, loadLocale, t } from '@/i18n'
import { type Locale, localeStorageKey } from '@/i18n/locales'

const requestAtom = atom(0)

export const selectLocaleAtom = atom(null, async (get, set, locale: Locale) => {
  // A slow download must not replace a language picked after it.
  const request = get(requestAtom) + 1
  set(requestAtom, request)
  try {
    const bundle = await loadLocale(locale)
    if (get(requestAtom) !== request) return
    activateLocale(locale, bundle)
  } catch (error) {
    console.error('Language failed to load:', error)
    if (get(requestAtom) === request) toast.error(t('language.loadFailed'))
    return
  }
  try {
    localStorage.setItem(localeStorageKey, locale)
  } catch {
    toast.error(t('language.notSaved'))
  }
})
