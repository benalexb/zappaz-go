import { useAtomValue } from 'jotai'
import { AlertCircle, Check, CheckCheck, Clock } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { selectedChatIsGroupAtom } from '@/atoms/chat-cache'
import { useFormat } from '@/hooks/use-format'
import type { ChatMessage } from '@/lib/chat/types'
import { cn } from '@/lib/utils'

const statusIcons = {
  error: AlertCircle,
  pending: Clock,
  sent: Check,
  delivered: CheckCheck,
  read: CheckCheck,
  played: CheckCheck,
}

export default function MessageMetadata({
  message,
  standalone = false,
  overlay = false,
}: {
  message: ChatMessage
  standalone?: boolean
  overlay?: boolean
}) {
  const { t } = useTranslation('chat')
  const format = useFormat()
  const group = useAtomValue(selectedChatIsGroupAtom)
  // In a group, the status is that of the first member who got or read the message, not of all.
  const received = ['delivered', 'read', 'played'].includes(message.status ?? '')
  const status = message.fromMe ? (group && received ? 'sent' : message.status) : null
  const StatusIcon = status && statusIcons[status]
  return (
    <div
      data-slot="message-metadata"
      className={cn(
        'mt-1 flex flex-wrap items-center justify-end gap-1.5 text-xs text-muted-foreground',
        standalone && 'ml-auto w-fit rounded-full bg-muted/80 px-2 py-1',
        overlay &&
          'pointer-events-none absolute inset-x-0 bottom-0 mt-0 rounded-b-md bg-linear-to-t from-black/70 to-transparent px-2 pb-1.5 pt-6 text-white [&>svg]:shrink-0',
      )}
    >
      {message.editedAt && !message.deletedAt && <span>{t('message.edited')}</span>}
      <time dateTime={message.orderAt} title={message.sentAt ? undefined : t('message.localTime')}>
        {format.time(message.sentAt ?? message.orderAt, { timeStyle: 'short' })}
      </time>
      {message.localStatus ? (
        <span role="status">{t(`message.localStatus.${message.localStatus}`)}</span>
      ) : (
        StatusIcon && <StatusIcon className="size-3.5" aria-label={t(`message.status.${status}`)} />
      )}
    </div>
  )
}
