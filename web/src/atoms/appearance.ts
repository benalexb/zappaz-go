import { atom } from 'jotai'
import { atomWithQuery } from 'jotai-tanstack-query'
import { toast } from 'sonner'
import { t } from '@/i18n'
import {
  type AppearanceTheme,
  appearanceStorageKey,
  resolveAppearanceTheme,
  themeName,
} from '@/lib/appearance'
import { getThemeCatalog, loadThemeStylesheet } from '@/services/appearance'

export const themeCatalogAtom = atomWithQuery(() => ({
  queryKey: ['appearance', 'themes'],
  queryFn: ({ signal }) => getThemeCatalog(signal),
  staleTime: Infinity,
  retry: false,
}))
export const selectedAppearanceAtom = atom<string | null>(null)
export const appearancePendingAtom = atom(false)
export const appearanceReadyAtom = atom(false)
/** The theme that did not load. The message is built when shown, in the active language. */
export const failedAppearanceAtom = atom<AppearanceTheme | null>(null)

export const selectAppearanceAtom = atom(null, async (get, set, theme: AppearanceTheme) => {
  if (get(appearancePendingAtom)) return
  set(appearancePendingAtom, true)
  set(failedAppearanceAtom, null)
  try {
    await loadThemeStylesheet(theme)
    set(selectedAppearanceAtom, theme.id)
    try {
      localStorage.setItem(appearanceStorageKey, theme.id)
    } catch {
      toast.error(t('account:appearance.notSaved'))
    }
  } catch (error) {
    console.error('Theme failed to load:', error)
    set(failedAppearanceAtom, theme)
    const name = themeName(theme, t('account:appearance.defaultTheme'))
    toast.error(t('account:appearance.themeFailed', { name }))
  } finally {
    set(appearancePendingAtom, false)
  }
})

export const initializeAppearanceAtom = atom(null, async (get, set, themes: AppearanceTheme[]) => {
  if (get(appearanceReadyAtom) || get(appearancePendingAtom)) return
  let savedId: string | null = null
  try {
    savedId = localStorage.getItem(appearanceStorageKey)
  } catch {
    toast.error(t('account:appearance.notRead'))
  }
  const theme = resolveAppearanceTheme(themes, savedId)
  if (theme) await set(selectAppearanceAtom, theme)
  set(appearanceReadyAtom, true)
})
