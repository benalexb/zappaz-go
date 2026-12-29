import { Plus } from 'lucide-react'
import { useState } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import ApiKeysTable from './api-keys/components/api-keys-table'
import ConnectedApps from './api-keys/components/connected-apps'
import CreateKeyDialog from './api-keys/components/create-key-dialog'

export default function ApiKeysPage() {
  const { t } = useTranslation('apiKeys')
  const [creating, setCreating] = useState(false)

  return (
    <div className="flex w-full flex-col gap-6">
      <header className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">{t('title')}</h1>
          <p className="mt-1 text-sm text-muted-foreground">{t('description')}</p>
        </div>
        <Button onClick={() => setCreating(true)}>
          <Plus aria-hidden="true" />
          {t('new')}
        </Button>
      </header>
      <ApiKeysTable />
      <p className="text-xs leading-relaxed text-muted-foreground">
        <Trans t={t} i18nKey="usage" components={{ code: <code className="text-foreground" /> }} />
      </p>
      <ConnectedApps />
      <CreateKeyDialog open={creating} onOpenChange={setCreating} />
    </div>
  )
}
