import { atom, useAtomValue, useSetAtom } from 'jotai'
import { AudioLines } from 'lucide-react'
import { useMemo, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { chatTranscriptsAtom, transcribeAtom } from '@/atoms/chat-transcripts'
import { Button } from '@/components/ui/button'
import { useErrorText } from '@/hooks/use-error-text'
import { ApiError } from '@/lib/api-error'
import type { ChatMessage } from '@/lib/chat/types'
import MessageText from './message-text'

/** Asking again changes nothing for these. */
const final = ['AI_AUDIO_TOO_LONG', 'MEDIA_UNAVAILABLE', 'UNSUPPORTED_MEDIA_TYPE']

/** Turns a voice message into text, and shows it. */
export default function MessageTranscript({
  message,
  text,
}: {
  message: ChatMessage
  /** The transcript, or its translation. */
  text: string | null
}) {
  const { t } = useTranslation('chat')
  const errorText = useErrorText()
  const entry = useAtomValue(
    useMemo(() => atom((get) => get(chatTranscriptsAtom)[message.id] ?? null), [message.id]),
  )
  const transcribe = useSetAtom(transcribeAtom)
  const box = useRef<HTMLDivElement>(null)
  const start = () => {
    // The button goes away, and the focus must not go with it.
    box.current?.focus({ preventScroll: true })
    transcribe(message)
  }
  const button = (label: string) => (
    <Button type="button" variant="outline" size="xs" onClick={start}>
      <AudioLines aria-hidden="true" />
      {label}
    </Button>
  )
  const code = entry?.state === 'failed' ? entry.code : null
  return (
    <div
      ref={box}
      tabIndex={-1}
      data-slot="message-transcript"
      className="mt-1.5 max-w-lg space-y-1 text-xs text-muted-foreground outline-none"
    >
      <span role="status" className="sr-only">
        {entry?.state === 'pending' && t('transcript.running')}
        {entry?.state === 'done' && entry.asked && t('transcript.ready')}
      </span>
      {!entry && button(t('transcript.start'))}
      {entry?.state === 'pending' && <p aria-hidden="true">{t('transcript.running')}</p>}
      {entry?.state === 'done' &&
        (entry.text ? (
          <>
            <p>{t('transcript.title')}</p>
            <div className="text-foreground">
              <MessageText text={text} />
            </div>
          </>
        ) : (
          <p>{t('transcript.nothing')}</p>
        ))}
      {entry?.state === 'failed' && (
        <>
          <p role="alert">
            {errorText(new ApiError('', 0, code ? { code } : undefined), t('transcript.failed'))}
          </p>
          {code === 'AI_NO_TRANSCRIPTION' && (
            <Button asChild variant="outline" size="xs">
              <Link to="/account">{t('translation.openAccount')}</Link>
            </Button>
          )}{' '}
          {!final.includes(code ?? '') && button(t('translation.again'))}
        </>
      )}
    </div>
  )
}
