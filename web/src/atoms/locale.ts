import { atom } from 'jotai'
import { toast } from 'sonner'
import { activateLocale, loadLocale, t } from '@/i18n'
import { type Locale, localeStorageKey } from '@/i18n/locales'

/** The language picked last, while it downloads. */
export const requestedLocaleAtom = atom<Locale | null>(null)

export const selectLocaleAtom = atom(null, async (get, set, locale: Locale) => {
  set(requestedLocaleAtom, locale)
  // A slow download must not replace a language picked after it.
  const replaced = () => get(requestedLocaleAtom) !== locale
  try {
    const bundle = await loadLocale(locale)
    if (replaced()) return
    activateLocale(locale, bundle)
  } catch (error) {
    console.error('Language failed to load:', error)
    if (replaced()) return
    set(requestedLocaleAtom, null)
    toast.error(t('language.loadFailed'))
    return
  }
  set(requestedLocaleAtom, null)
  try {
    localStorage.setItem(localeStorageKey, locale)
  } catch {
    toast.error(t('language.notSaved'))
  }
})
