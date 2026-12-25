import { useAtomValue, useSetAtom } from 'jotai'
import { type ReactNode, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { appearanceReadyAtom, initializeAppearanceAtom, themeCatalogAtom } from '@/atoms/appearance'
import { Spinner } from '@/components/ui/spinner'
import { t as translate } from '@/i18n'

export default function AppearanceProvider({ children }: { children: ReactNode }) {
  const { t } = useTranslation('layout')
  const catalog = useAtomValue(themeCatalogAtom)
  const ready = useAtomValue(appearanceReadyAtom)
  const initialize = useSetAtom(initializeAppearanceAtom)
  const setReady = useSetAtom(appearanceReadyAtom)
  useEffect(() => {
    if (catalog.data) void initialize(catalog.data)
    else if (catalog.error) {
      toast.error(translate('layout:error.themeCatalog'))
      setReady(true)
    }
  }, [catalog.data, catalog.error, initialize, setReady])

  // Render the interface only after the saved palette is ready, avoiding a theme flash.
  if (!ready)
    return (
      <div role="status" className="flex min-h-dvh items-center justify-center">
        <Spinner aria-label={t('loading.appearance')} />
      </div>
    )
  return children
}
