import { useTranslation } from 'react-i18next'
import { useFormat } from '@/hooks/use-format'
import type { WebhookLog } from '@/services/types'
import LogStatus from '../LogStatus'

interface RealtimeLogDetailsHeaderProps {
  log: WebhookLog | null
}

export function RealtimeLogDetailsHeader({ log }: RealtimeLogDetailsHeaderProps) {
  const { t } = useTranslation('logs')
  const format = useFormat()
  return (
    <div className="items-start flex flex-col gap-2 mb-4 p-3 border rounded-md">
      <div className="flex w-full items-start justify-between gap-3">
        <p className="min-w-0 text-xs text-muted-foreground">
          {t('detail.webhook')}{' '}
          <span className="text-accent-foreground">{log?.webhookDisplayName || ''}</span>
        </p>
        <LogStatus status={log?.response?.status || 0} />
      </div>

      <p className="text-xs text-muted-foreground">
        {t('detail.event')} <span className="text-accent-foreground">{log?.event || ''}</span>
      </p>
      <p className="text-xs text-muted-foreground">
        {t('detail.date')}{' '}
        <span className="text-accent-foreground">
          {log?.createdAt ? format.dateTime(log.createdAt) : ''}
        </span>
      </p>
      <p className="text-xs text-muted-foreground">
        {t('detail.webhookId')}{' '}
        <span className="text-accent-foreground">{log?.webhookId || ''}</span>
      </p>
      <p className="text-xs text-muted-foreground">
        {t('detail.url')} <span className="text-accent-foreground">{log?.url || ''}</span>
      </p>
    </div>
  )
}
