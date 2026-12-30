import { useSetAtom } from 'jotai'
import { useTranslation } from 'react-i18next'
import { type TranslationEntry, tooLong, translateAgainAtom } from '@/atoms/chat-translation'
import type { ChatMessage } from '@/lib/chat/types'
import { cn } from '@/lib/utils'

/** The line under a received message that says what is shown, and lets the person change it. */
export default function MessageTranslation({
  message,
  translation,
  original,
  onOriginalChange,
  className,
}: {
  message: ChatMessage
  translation: TranslationEntry
  original: boolean
  onOriginalChange: (original: boolean) => void
  className?: string
}) {
  const { t } = useTranslation('chat')
  const again = useSetAtom(translateAgainAtom)
  if (translation.state === 'done' && translation.text === null) return null
  const action = (label: string, onClick: () => void) => (
    <button
      type="button"
      onClick={onClick}
      className="rounded-sm font-medium underline underline-offset-2 hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
    >
      {label}
    </button>
  )
  return (
    <p
      data-slot="message-translation"
      className={cn('mt-1 flex flex-wrap gap-x-1.5 text-xs text-muted-foreground', className)}
    >
      {translation.state === 'pending' && t('translation.running')}
      {translation.state === 'done' && (
        <>
          {!original && <span>{t('translation.translated')}</span>}
          {action(t(original ? 'translation.showTranslation' : 'translation.showOriginal'), () =>
            onOriginalChange(!original),
          )}
        </>
      )}
      {translation.state === 'failed' &&
        (translation.code === tooLong ? (
          t('translation.tooLong')
        ) : (
          <>
            <span>{t('translation.notTranslated')}</span>
            {action(t('translation.again'), () => again(message))}
          </>
        ))}
    </p>
  )
}
