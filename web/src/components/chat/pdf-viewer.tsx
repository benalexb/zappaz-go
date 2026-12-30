import { Download, Loader2, X } from 'lucide-react'
import { lazy } from 'react'
import { useTranslation } from 'react-i18next'
import { LazyContent } from '@/components/lazy-content'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from '@/components/ui/dialog'
import { useChatMedia } from '@/hooks/use-chat-media'
import { useFormat } from '@/hooks/use-format'
import type { ChatMediaMessage } from '@/lib/chat/media-library'
import { contactInitials } from '@/lib/chat/types'
import ContactAvatar from './contact-avatar'
import { useSenderName } from './use-participant-name'

const PdfDocument = lazy(() => import('./pdf-document'))

export default function PdfViewer({
  message,
  initialBlob,
  displayName,
  avatarUrl,
  onClose,
  onRestoreFocus,
}: {
  message: ChatMediaMessage
  initialBlob: Blob | null
  displayName: string
  avatarUrl?: string | null
  onClose: () => void
  onRestoreFocus: () => void
}) {
  const { t } = useTranslation(['chat', 'common'])
  const format = useFormat()
  const { blob, url, state, retry } = useChatMedia(message.media, true, initialBlob, 'immediate')
  const name = message.media.fileName ?? t('pdf.fileName')
  const sender = useSenderName()(message, displayName)
  const date = format.dateTime(message.sentAt ?? message.orderAt, {
    dateStyle: 'short',
    timeStyle: 'short',
  })
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <DialogContent
        showCloseButton={false}
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          onRestoreFocus()
        }}
        className="dark fixed inset-0 flex h-dvh max-h-dvh w-screen max-w-none translate-x-0 translate-y-0 flex-col gap-0 overflow-hidden rounded-none border-0 bg-background p-0 text-foreground shadow-none scheme-dark sm:max-w-none data-[state=open]:zoom-in-100 data-[state=closed]:zoom-out-100"
        data-slot="pdf-viewer"
      >
        <DialogTitle className="sr-only">{t('pdf.title', { name })}</DialogTitle>
        <DialogDescription className="sr-only">{t('pdf.description')}</DialogDescription>
        <header className="flex shrink-0 items-center gap-3 border-b px-3 py-3 md:px-6">
          <ContactAvatar
            initials={contactInitials(sender)}
            avatarUrl={message.fromMe ? null : (avatarUrl ?? null)}
            className="size-9 shrink-0"
          />
          <div className="min-w-0 flex-1">
            <p className="truncate text-sm font-semibold" title={`${sender} · ${name}`}>
              {`${sender} · ${name}`}
            </p>
            <p className="truncate text-xs text-muted-foreground">{date}</p>
          </div>
          {url ? (
            <Button variant="ghost" size="icon" asChild>
              <a
                href={url}
                download={name}
                aria-label={t('pdf.download')}
                title={t('pdf.download')}
              >
                <Download aria-hidden="true" />
              </a>
            </Button>
          ) : (
            <Button variant="ghost" size="icon" disabled aria-label={t('pdf.download')}>
              <Download aria-hidden="true" />
            </Button>
          )}
          <DialogClose asChild>
            <Button variant="ghost" size="icon" aria-label={t('pdf.close')} title={t('pdf.close')}>
              <X aria-hidden="true" />
            </Button>
          </DialogClose>
        </header>
        <div className="relative flex min-h-0 flex-1 flex-col">
          {state === 'error' ? (
            <div
              role="alert"
              className="flex flex-1 flex-col items-center justify-center gap-4 px-6 text-center text-sm"
            >
              <p>{t('pdf.downloadFailed')}</p>
              <Button variant="outline" onClick={retry}>
                {t('common:retry')}
              </Button>
            </div>
          ) : blob ? (
            <LazyContent fallback={<PdfLoading />}>
              <PdfDocument key={message.id} blob={blob} />
            </LazyContent>
          ) : (
            <PdfLoading />
          )}
        </div>
      </DialogContent>
    </Dialog>
  )
}

function PdfLoading() {
  const { t } = useTranslation('chat')
  return (
    <div
      role="status"
      className="flex flex-1 items-center justify-center gap-2 text-sm text-muted-foreground"
    >
      <Loader2 aria-hidden="true" className="size-5 motion-safe:animate-spin" />
      {t('pdf.loading')}
    </div>
  )
}
