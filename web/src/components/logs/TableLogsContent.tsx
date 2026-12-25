'use client'

import { Eye, FileSearch } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'
import { TableCell, TableRow } from '@/components/ui/table'
import { useFormat } from '@/hooks/use-format'
import type { WebhookLog } from '@/services/types'
import LogStatus from './LogStatus'

interface TableLogsContentProps {
  logs: WebhookLog[]
  onViewDetails: (log: WebhookLog) => void
}

export default function TableLogsContent({ logs, onViewDetails }: TableLogsContentProps) {
  const { t } = useTranslation('logs')
  const format = useFormat()
  if (!logs || logs.length === 0) {
    return (
      <TableRow>
        <TableCell colSpan={5} className="p-0 whitespace-normal">
          <EmptyState
            icon={FileSearch}
            title={t('empty.title')}
            description={t('empty.description')}
            className="rounded-none border-0"
          />
        </TableCell>
      </TableRow>
    )
  }

  return (
    <>
      {logs.map((item) => (
        <TableRow key={item.id}>
          <TableCell className="font-medium">
            <LogStatus status={item?.response?.status} />
          </TableCell>
          <TableCell>{item.webhookDisplayName}</TableCell>
          <TableCell>{item.event}</TableCell>
          <TableCell>{item.createdAt ? format.dateTime(item.createdAt) : ''}</TableCell>
          <TableCell className="text-end">
            <Button
              onClick={() => onViewDetails(item)}
              variant="outline"
              aria-label={t('table.viewDetails', { event: item.event })}
            >
              <Eye />
            </Button>
          </TableCell>
        </TableRow>
      ))}
    </>
  )
}
