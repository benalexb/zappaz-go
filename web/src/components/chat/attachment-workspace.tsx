import { Loader2, Pencil, Plus, RotateCcw, Send, Trash2, X } from 'lucide-react'
import { lazy, type ReactNode, useCallback, useEffect, useRef, useState } from 'react'
import { flushSync } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { LazyContent } from '@/components/lazy-content'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Textarea } from '@/components/ui/textarea'
import { TooltipProvider } from '@/components/ui/tooltip'
import { useErrorText } from '@/hooks/use-error-text'
import { useFormat } from '@/hooks/use-format'
import { insertEmoji } from '@/lib/chat/emoji'
import type { Mention } from '@/lib/chat/mentions'
import { cn } from '@/lib/utils'
import AttachmentPreview from './attachment-preview'
import EmojiMenu from './emoji-menu'
import MessageComposer from './message-composer'
import { captionTooLong, useAttachmentQueue } from './use-attachment-queue'
import { useTextMenus } from './use-text-menus'

const AttachmentImageEditor = lazy(() => import('./attachment-image-editor'))
const editableTypes = new Set(['image/jpeg', 'image/png', 'image/webp'])

/** Its file can take long or never arrive, so this has the way out that the editor has later. */
function EditorLoading({ onBack }: { onBack: () => void }) {
  const { t } = useTranslation(['chat', 'common'])
  const backRef = useRef<HTMLButtonElement>(null)
  // The button that opened the editor is gone, and Escape needs the focus in here.
  useEffect(() => backRef.current?.focus(), [])
  return (
    // tabIndex keeps the focus in here after a click next to the button.
    // biome-ignore lint/a11y/noStaticElementInteractions: Escape is a shortcut for the button inside.
    <div
      tabIndex={-1}
      className="flex flex-1 flex-col items-center justify-center gap-4 p-6 text-sm text-muted-foreground outline-none"
      onKeyDown={(event) => {
        if (event.key !== 'Escape') return
        event.preventDefault()
        onBack()
      }}
    >
      <p role="status">{t('attachments.editorLoading')}</p>
      <Button ref={backRef} type="button" variant="outline" onClick={onBack}>
        {t('common:back')}
      </Button>
    </div>
  )
}

export default function AttachmentWorkspace({
  children,
  draftKey,
  disabled,
  onSend,
}: {
  children: ReactNode
  draftKey: string
  disabled?: boolean
  onSend: (
    text: string,
    file?: File,
    voice?: boolean,
    mentions?: string[],
    original?: string,
  ) => boolean | Promise<boolean>
}) {
  const { t } = useTranslation('chat')
  const errorText = useErrorText()
  const format = useFormat()
  const queue = useAttachmentQueue(onSend, disabled)
  const [editing, setEditing] = useState(false)
  const [discard, setDiscard] = useState<'all' | 'edit' | null>(null)
  const inputRef = useRef<HTMLInputElement>(null)
  const captionRef = useRef<HTMLTextAreaElement>(null)
  const [captionErrorItem, setCaptionErrorItem] = useState<string | null>(null)
  const headingRef = useRef<HTMLHeadingElement>(null)
  const composeRef = useRef<HTMLDivElement>(null)
  const previousOpen = useRef(false)
  const max = queue.maxFileSizeMb === null ? '…' : format.number(queue.maxFileSizeMb)
  const open = queue.items.length > 0
  const selected = queue.selected
  const selectedFile = selected?.file
  const updateCaption = (caption: string, mentions?: Mention[]) => {
    setCaptionErrorItem(null)
    if (selected) queue.update(selected.id, { caption, ...(mentions && { mentions }) })
  }
  const menus = useTextMenus({
    input: captionRef,
    text: selected?.caption ?? '',
    chosen: selected?.mentions ?? [],
    maxLength: 4096,
    disabled: queue.sending || selected?.uncertain,
    onChange: updateCaption,
    menuClassName: 'inset-x-0 md:inset-x-0',
  })
  const leaveEditor = () => {
    // The heading is not in the page while the editor is open.
    flushSync(() => setEditing(false))
    requestAnimationFrame(() => headingRef.current?.focus())
  }
  const isPdf = selectedFile?.type === 'application/pdf'
  const [pdfInfo, setPdfInfo] = useState<{ file: File; pages: number } | null>(null)
  const onPdfLoad = useCallback(
    (pages: number) => {
      if (selectedFile)
        setPdfInfo((current) =>
          current?.file === selectedFile && current.pages === pages
            ? current
            : { file: selectedFile, pages },
        )
    },
    [selectedFile],
  )
  const pdfPages = pdfInfo?.file === selectedFile ? pdfInfo?.pages : undefined
  useEffect(() => {
    if (open && !previousOpen.current) headingRef.current?.focus()
    if (!open && previousOpen.current)
      composeRef.current?.querySelector<HTMLButtonElement>('[data-slot="composer-attach"]')?.focus()
    previousOpen.current = open
  }, [open])
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div
        ref={composeRef}
        className={cn('min-h-0 flex-1 flex-col', open ? 'hidden' : 'flex')}
        inert={open}
      >
        {children}
        <MessageComposer
          draftKey={draftKey}
          disabled={disabled}
          onSend={onSend}
          onAttach={(files, caption, mentions) => queue.add(files, caption, mentions) ?? false}
        />
      </div>
      {open && selected && (
        <section
          aria-label={t('attachments.region')}
          className="flex min-h-0 flex-1 flex-col bg-background"
          aria-busy={queue.sending}
          onKeyDown={(event) => {
            if (
              event.key === 'Escape' &&
              // A key held down to leave the editor.
              !event.repeat &&
              !event.defaultPrevented &&
              !editing &&
              !queue.sending
            ) {
              event.preventDefault()
              setDiscard('all')
            }
          }}
        >
          {!editing && (
            <header className="flex shrink-0 items-center gap-2 border-b px-3 py-2 md:px-5">
              <Button
                variant="ghost"
                size="icon"
                aria-label={t('attachments.cancel')}
                disabled={queue.sending}
                onClick={() => setDiscard('all')}
              >
                <X aria-hidden="true" />
              </Button>
              <div className="min-w-0 flex-1">
                <h3
                  ref={headingRef}
                  tabIndex={-1}
                  className="truncate text-sm font-medium outline-none"
                  title={isPdf ? selected.file.name : undefined}
                >
                  {isPdf ? selected.file.name : t('attachments.title')}
                </h3>
                <p className="truncate text-xs text-muted-foreground">
                  {isPdf
                    ? pdfPages
                      ? t('attachments.pages', { count: pdfPages })
                      : t('attachments.pdf')
                    : selected.file.name}
                </p>
              </div>
              {selected.file !== selected.original && (
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={t('attachments.restore')}
                  disabled={queue.sending || selected.uncertain}
                  onClick={() => queue.update(selected.id, { file: selected.original })}
                >
                  <RotateCcw aria-hidden="true" />
                </Button>
              )}
              {editableTypes.has(selected.file.type) && (
                <Button
                  variant="outline"
                  size="sm"
                  disabled={queue.sending || selected.uncertain}
                  onClick={() => setEditing(true)}
                >
                  <Pencil aria-hidden="true" />
                  {t('attachments.edit')}
                </Button>
              )}
              <Button
                variant="ghost"
                size="icon"
                aria-label={t('attachments.remove')}
                disabled={queue.sending}
                onClick={() => queue.remove(selected.id)}
              >
                <Trash2 aria-hidden="true" />
              </Button>
            </header>
          )}
          {queue.error && (
            <p role="alert" className="shrink-0 px-4 py-2 text-xs text-destructive">
              {queue.error.key === 'limitUnavailable'
                ? t('sizeLimitUnavailable')
                : queue.error.key === 'unconfirmedReason'
                  ? t('attachments.errors.unconfirmedReason', {
                      reason: errorText(queue.error.cause, t('attachments.errors.confirm')),
                    })
                  : queue.error.key === 'refused'
                    ? errorText(queue.error.cause, t('composer.errors.send'))
                    : t(`attachments.errors.${queue.error.key}`, { max })}
            </p>
          )}
          {editing ? (
            <LazyContent onBack={leaveEditor} fallback={<EditorLoading onBack={leaveEditor} />}>
              <AttachmentImageEditor
                key={selected.id}
                file={selected.file}
                onApply={(file) => {
                  queue.update(selected.id, { file })
                  leaveEditor()
                }}
                onCancel={() => setDiscard('edit')}
              />
            </LazyContent>
          ) : (
            <>
              <div className="flex min-h-0 flex-1 items-center justify-center overflow-hidden bg-muted/20 p-3 md:p-6">
                <AttachmentPreview key={selected.id} file={selected.file} onPdfLoad={onPdfLoad} />
              </div>
              <div className="shrink-0 space-y-3 border-t p-3 md:px-5 md:py-4">
                <div className="relative min-w-0">
                  {menus.menu}
                  <Textarea
                    key={selected.id}
                    ref={captionRef}
                    aria-label={t('attachments.caption')}
                    placeholder={t('attachments.captionPlaceholder')}
                    rows={1}
                    maxLength={4096}
                    value={selected.caption}
                    disabled={queue.sending || selected.uncertain}
                    {...menus.aria}
                    onChange={(event) => {
                      if (!menus.onType(event)) updateCaption(event.target.value)
                    }}
                    onSelect={menus.onSelect}
                    onBlur={menus.onBlur}
                    onKeyDown={(event) => {
                      if (!event.nativeEvent.isComposing) menus.onKeyDown(event)
                    }}
                    className="max-h-24 min-h-11 resize-none bg-muted/30 pr-12 shadow-none"
                  />
                  <div className="absolute right-0.5 bottom-0.5">
                    <TooltipProvider>
                      <EmojiMenu
                        key={selected.id}
                        disabled={queue.sending || selected.uncertain || !!disabled}
                        onSelect={(emoji) => {
                          const input = captionRef.current
                          if (!input || queue.sending || selected.uncertain || disabled) return
                          const result = insertEmoji(
                            selected.caption,
                            emoji,
                            input.selectionStart,
                            input.selectionEnd,
                          )
                          if (!result) {
                            setCaptionErrorItem(selected.id)
                            return
                          }
                          updateCaption(result.value)
                          requestAnimationFrame(() => {
                            input.setSelectionRange(result.cursor, result.cursor)
                          })
                        }}
                      />
                    </TooltipProvider>
                  </div>
                </div>
                {captionErrorItem === selected.id && (
                  <p role="alert" className="text-xs text-destructive">
                    {t('attachments.captionEmoji')}
                  </p>
                )}
                <div className="flex items-center gap-3">
                  <fieldset
                    aria-label={t('attachments.files')}
                    className="flex min-w-0 flex-1 gap-2 overflow-x-auto py-1"
                  >
                    {queue.items.map((item, index) => (
                      <button
                        key={item.id}
                        type="button"
                        aria-label={t('attachments.select', {
                          index: index + 1,
                          name: item.file.name,
                        })}
                        aria-pressed={item.id === selected.id}
                        disabled={queue.sending}
                        onClick={() => queue.setSelectedId(item.id)}
                        className={cn(
                          'relative flex size-14 shrink-0 items-center justify-center overflow-hidden rounded-md border-2 bg-muted/30 p-0.5 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:opacity-50',
                          item.id === selected.id ? 'border-primary' : 'border-transparent',
                          item.uncertain && 'border-destructive',
                        )}
                      >
                        <AttachmentPreview file={item.file} thumbnail />
                        {item.uncertain && (
                          <span className="sr-only">{t('attachments.unconfirmed')}</span>
                        )}
                      </button>
                    ))}
                    <Button
                      variant="outline"
                      className="size-14 shrink-0"
                      aria-label={t('attachments.add')}
                      disabled={queue.sending}
                      onClick={() => inputRef.current?.click()}
                    >
                      <Plus aria-hidden="true" />
                    </Button>
                  </fieldset>
                  <Button
                    size="icon-lg"
                    className="size-12 shrink-0 rounded-full"
                    aria-label={t('attachments.send', { count: queue.items.length })}
                    disabled={
                      disabled ||
                      queue.sending ||
                      queue.items.some((item) => item.uncertain || captionTooLong(item))
                    }
                    onClick={() => {
                      void queue.send()
                    }}
                  >
                    {queue.sending ? (
                      <Loader2 aria-hidden="true" className="motion-safe:animate-spin" />
                    ) : (
                      <Send aria-hidden="true" />
                    )}
                  </Button>
                </div>
                <p role="status" className="text-xs text-muted-foreground">
                  {queue.sending
                    ? t('attachments.sending', { count: queue.items.length })
                    : disabled
                      ? t('attachments.unavailable')
                      : t('attachments.summary', { count: queue.items.length, max })}
                </p>
              </div>
            </>
          )}
          <input
            ref={inputRef}
            type="file"
            multiple
            className="hidden"
            aria-label={t('attachments.addMore')}
            onChange={(event) => {
              queue.add(Array.from(event.target.files ?? []))
              event.target.value = ''
            }}
          />
        </section>
      )}
      <Dialog
        open={discard !== null}
        onOpenChange={(value) => {
          if (!value) setDiscard(null)
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {discard === 'edit'
                ? t('attachments.discardEditTitle')
                : t('attachments.discardTitle')}
            </DialogTitle>
            <DialogDescription>
              {discard === 'edit'
                ? t('attachments.discardEditDescription')
                : t('attachments.discardDescription')}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDiscard(null)}>
              {t('attachments.keep')}
            </Button>
            <Button
              variant="destructive"
              onClick={() => {
                if (discard === 'all') queue.clear()
                else leaveEditor()
                setDiscard(null)
              }}
            >
              {t('attachments.discard')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
