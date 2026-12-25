'use client'

import { useSetAtom } from 'jotai'
import { CirclePlus } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { isCreateSessionModalOpenAtom } from '@/atoms/ui'

export default function CreateSessionCard() {
  const { t } = useTranslation('sessions')
  const setOpen = useSetAtom(isCreateSessionModalOpenAtom)

  return (
    <button
      type="button"
      onClick={() => setOpen(true)}
      className="relative flex h-44 w-full min-w-0 flex-col justify-between overflow-hidden rounded-lg border bg-card p-4 text-center shadow-xs transition-colors hover:bg-accent/70 dark:border-accent dark:hover:bg-accent/10"
    >
      <div className="w-full h-full flex items-start gap-2">
        <div className="w-full flex h-full flex-col items-center gap-1 justify-center">
          <CirclePlus size={40} aria-hidden="true" className="mb-1 text-muted-foreground" />
          <p className="text-lg font-medium">{t('add.title')}</p>
          <p className="text-sm text-muted-foreground">{t('add.description')}</p>
        </div>
      </div>
    </button>
  )
}
