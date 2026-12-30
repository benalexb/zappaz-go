import { useSetAtom } from 'jotai'
import { useRef } from 'react'
import { useTranslation } from 'react-i18next'
import type { SpokenMessage } from '@/atoms/chat-transcripts'
import { type TranslationEntry, tooLong, translateAgainAtom } from '@/atoms/chat-translation'
import { cn } from '@/lib/utils'

const action = (label: string, onClick: () => void) => (
  <button
    type="button"
    onClick={onClick}
    className="rounded-sm font-medium underline underline-offset-2 hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
  >
    {label}
  </button>
)
const lineClass = 'mt-1 flex flex-wrap gap-x-1.5 text-xs text-muted-foreground outline-none'

/** The line under a sent message that is a translation of what the person typed. */
export function MessageOriginal({
  original,
  onOriginalChange,
  className,
}: {
  original: boolean
  onOriginalChange: (original: boolean) => void
  className?: string
}) {
  const { t } = useTranslation('chat')
  return (
    <p data-slot="message-original" className={cn(lineClass, className)}>
      <span>{t(original ? 'writing.typed' : 'translation.translated')}</span>
      {action(t(original ? 'writing.showSent' : 'writing.showTyped'), () =>
        onOriginalChange(!original),
      )}
    </p>
  )
}

/** The line under a received message that says what is shown, and lets the person change it. */
export default function MessageTranslation({
  message,
  translation,
  original,
  onOriginalChange,
  className,
}: {
  message: SpokenMessage
  translation: TranslationEntry
  original: boolean
  onOriginalChange: (original: boolean) => void
  className?: string
}) {
  const { t } = useTranslation('chat')
  const again = useSetAtom(translateAgainAtom)
  const line = useRef<HTMLParagraphElement>(null)
  if (translation.state === 'done' && translation.text === null) return null
  return (
    <p
      ref={line}
      tabIndex={-1}
      data-slot="message-translation"
      className={cn(lineClass, className)}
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
            {action(t('translation.again'), () => {
              // The button goes away while the message is translated, and the focus must not go with it.
              line.current?.focus({ preventScroll: true })
              again(message)
            })}
          </>
        ))}
    </p>
  )
}
