import { useRegisterSW } from 'virtual:pwa-register/react'
import { useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { t as translate } from '@/i18n'

export default function PwaUpdatePrompt() {
  const { t } = useTranslation('layout')
  const {
    needRefresh: [needRefresh, setNeedRefresh],
    updateServiceWorker,
  } = useRegisterSW({
    onRegisterError: () => {
      toast.error(translate('layout:pwa.registerFailed'))
    },
  })

  useEffect(() => {
    if (!needRefresh) return
    toast(t('pwa.available'), {
      id: 'pwa-update',
      description: t('pwa.description'),
      duration: Infinity,
      onDismiss: () => setNeedRefresh(false),
      action: {
        label: t('pwa.update'),
        onClick: () => {
          void updateServiceWorker(true).catch(() => {
            toast.error(translate('layout:pwa.updateFailed'))
          })
        },
      },
      cancel: { label: t('pwa.later'), onClick: () => setNeedRefresh(false) },
    })
  }, [needRefresh, setNeedRefresh, t, updateServiceWorker])

  // Separate from the effect above, so that a language change updates the open notice in place.
  useEffect(() => {
    if (!needRefresh) return
    return () => {
      toast.dismiss('pwa-update')
    }
  }, [needRefresh])

  return null
}
