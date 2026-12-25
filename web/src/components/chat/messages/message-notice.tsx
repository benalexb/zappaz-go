import { LockKeyhole, Timer, Unplug } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { messageText } from '@/lib/chat/message-text'
import type { MessageDTO } from '@/lib/chat/schemas'

export default function MessageNotice({ message }: { message: MessageDTO }) {
  const { t } = useTranslation('message')
  const Icon =
    message.type === 'unavailable'
      ? Unplug
      : message.system?.kind === 'block_contact'
        ? LockKeyhole
        : Timer
  const duration = message.system?.duration ?? 0
  const days = duration / 86400
  return (
    <div data-slot="message-notice" className="flex max-w-72 items-start gap-2.5 text-sm">
      <Icon className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      <div className="min-w-0 space-y-1">
        <p>{messageText(message, t)}</p>
        {duration > 0 && (
          <p className="text-xs text-muted-foreground">
            {Number.isInteger(days)
              ? t('system.days', { count: days })
              : t('system.seconds', { count: duration })}
          </p>
        )}
      </div>
    </div>
  )
}
