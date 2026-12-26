import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import AIVoice from '@/components/kokonutui/ai-voice'
import { useErrorText } from '@/hooks/use-error-text'
import { useFormat } from '@/hooks/use-format'
import { isRefused } from '@/lib/api-error'
import { useVoiceRecorder } from './use-voice-recorder'

export default function VoiceRecorder({
  disabled,
  onSend,
  onClose,
}: {
  disabled?: boolean
  onSend: (file: File) => boolean | Promise<boolean>
  onClose: () => void
}) {
  const { t } = useTranslation('chat')
  const format = useFormat()
  const errorText = useErrorText()
  const recorder = useVoiceRecorder(Boolean(disabled))
  const [sending, setSending] = useState(false)
  const [uncertain, setUncertain] = useState(false)
  const [error, setError] = useState<{
    key: 'preview' | 'playback' | 'unconfirmed' | 'send'
    cause?: unknown
  } | null>(null)
  const recorderErrorText =
    recorder.error === 'limit'
      ? t('sizeLimitUnavailable')
      : recorder.error &&
        t(`voice.errors.${recorder.error}`, {
          max: format.number((recorder.maxBytes ?? 0) / 1024 / 1024),
        })
  const [playing, setPlaying] = useState(false)
  const [position, setPosition] = useState(0)
  const audioRef = useRef<HTMLAudioElement>(null)
  const sendLock = useRef(false)
  const mounted = useRef(false)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])
  useEffect(() => {
    const audio = audioRef.current
    if (!audio || !recorder.preview) return
    const url = URL.createObjectURL(recorder.preview)
    audio.src = url
    return () => {
      audio.pause()
      audio.removeAttribute('src')
      audio.load()
      URL.revokeObjectURL(url)
    }
  }, [recorder.preview])

  async function play() {
    const audio = audioRef.current
    if (!audio) return
    if (!audio.paused) {
      audio.pause()
      return
    }
    setError(null)
    try {
      await audio.play()
    } catch {
      setError({ key: 'preview' })
    }
  }
  async function send() {
    if (sendLock.current || disabled || uncertain) return
    sendLock.current = true
    setSending(true)
    setError(null)
    audioRef.current?.pause()
    try {
      const file = await recorder.finish()
      if (!file || !mounted.current) return
      if (await onSend(file)) {
        if (mounted.current) onClose()
      } else if (mounted.current) {
        setUncertain(true)
        setError({ key: 'unconfirmed' })
      }
    } catch (cause) {
      if (mounted.current) {
        setUncertain(!isRefused(cause))
        setError({ key: 'send', cause })
      }
    } finally {
      sendLock.current = false
      if (mounted.current) setSending(false)
    }
  }
  return (
    <>
      {/* biome-ignore lint/a11y/useMediaCaption: This previews a fresh microphone recording without a transcript. */}
      <audio
        ref={audioRef}
        className="hidden"
        onPlay={() => setPlaying(true)}
        onPause={() => setPlaying(false)}
        onEnded={() => {
          setPlaying(false)
          setPosition(0)
        }}
        onTimeUpdate={(event) => setPosition(event.currentTarget.currentTime)}
        onError={() => {
          setPlaying(false)
          setError({ key: 'playback' })
        }}
      />
      <AIVoice
        recording={recorder.status === 'recording'}
        requesting={recorder.status === 'requesting'}
        playing={playing}
        sending={sending}
        disabled={disabled}
        canResume={recorder.status !== 'ready'}
        uncertain={uncertain}
        seconds={playing ? position : recorder.seconds}
        levels={recorder.levels}
        canPreview={Boolean(recorder.preview)}
        onDiscard={() => {
          recorder.discard()
          onClose()
        }}
        onPause={recorder.pause}
        onResume={() => {
          setError(null)
          audioRef.current?.pause()
          if (recorder.status === 'idle') void recorder.start()
          else recorder.resume()
        }}
        onPlay={() => {
          void play()
        }}
        onSend={() => {
          void send()
        }}
      />
      {(error || recorderErrorText) && (
        <p role="alert" className="px-3 pb-2 text-xs text-destructive">
          {error
            ? errorText(
                error.cause,
                t(isRefused(error.cause) ? 'composer.errors.send' : `voice.errors.${error.key}`),
              )
            : recorderErrorText}
        </p>
      )}
    </>
  )
}
