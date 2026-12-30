import { useAtom, useAtomValue, useSetAtom } from 'jotai'
import { ArrowUp, Languages, Loader2, Mic, Plus, X, Zap } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { mediaLimitsAtom } from '@/atoms/media'
import { quickMessagesAtom } from '@/atoms/quick-messages'
import { sessionsAtom, updateSessionAtom } from '@/atoms/session'
import {
  chatDraftMentionsAtom,
  chatDraftsAtom,
  chatQuickMessageManagerAtom,
  chatRepliesAtom,
  chatSessionIdAtom,
} from '@/atoms/ui'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '@/components/ui/tooltip'
import { useErrorText } from '@/hooks/use-error-text'
import { useFormat } from '@/hooks/use-format'
import { insertEmoji } from '@/lib/chat/emoji'
import { encodeMentions, type Mention, mentionText } from '@/lib/chat/mentions'
import { messagePreview } from '@/lib/chat/message-text'
import {
  filterQuickMessages,
  type QuickMessage,
  quickMessageSearch,
} from '@/lib/chat/quick-messages'
import { isAnotherText } from '@/lib/chat/translation'
import { handleMenuKey } from './composer-menu'
import EmojiMenu from './emoji-menu'
import QuickMessageManager from './quick-message-manager'
import QuickMessageMenu from './quick-message-menu'
import { useDraftTranslation } from './use-draft-translation'
import { useMentionMenu } from './use-mention-menu'
import { useParticipantName, useSenderName } from './use-participant-name'
import VoiceRecorder from './voice-recorder'

interface MessageComposerProps {
  draftKey: string
  disabled?: boolean
  onSend: (
    text: string,
    file?: File,
    voice?: boolean,
    mentions?: string[],
    original?: string,
  ) => boolean | Promise<boolean>
  onAttach: (files: File[], caption: string, mentions: Mention[]) => boolean
}

export default function MessageComposer({
  draftKey,
  disabled,
  onSend,
  onAttach,
}: MessageComposerProps) {
  const { t } = useTranslation('chat')
  const format = useFormat()
  const { t: tMessage } = useTranslation('message')
  const [drafts, setDrafts] = useAtom(chatDraftsAtom)
  const mediaLimits = useAtomValue(mediaLimitsAtom)
  const maxFileSizeMb = mediaLimits.data?.maxFileSizeMb
  const max = maxFileSizeMb && format.number(maxFileSizeMb)
  const draft = drafts[draftKey] ?? ''
  const [draftMentions, setDraftMentions] = useAtom(chatDraftMentionsAtom)
  const chosen = draftMentions[draftKey] ?? []
  const outgoing = encodeMentions(draft, chosen)
  const [replies, setReplies] = useAtom(chatRepliesAtom)
  const reply = replies[draftKey]
  const [sending, setSending] = useState(false)
  const [recording, setRecording] = useState(false)
  const sendLock = useRef(false)
  const textInput = useRef<HTMLTextAreaElement>(null)
  /** All of the draft is selected, so the next key replaces it. */
  const allSelected = useRef(false)
  const sessionId = useAtomValue(chatSessionIdAtom)
  const sessions = useAtomValue(sessionsAtom)
  const session = sessions.data?.data.find((item) => item.id === sessionId)
  const [{ mutate: updateSession, isPending: updatingSignature }] = useAtom(updateSessionAtom)
  const quickMessages = useAtomValue(quickMessagesAtom)
  const openManager = useSetAtom(chatQuickMessageManagerAtom)
  const [focused, setFocused] = useState(false)
  const [dismissed, setDismissed] = useState(false)
  const [highlighted, setHighlighted] = useState('')
  const [menuAria, setMenuAria] = useState<{ listId: string; optionId: string | undefined } | null>(
    null,
  )
  const updateMenuAria = useCallback((listId: string, optionId: string | undefined) => {
    setMenuAria((previous) =>
      previous?.listId === listId && previous.optionId === optionId
        ? previous
        : { listId, optionId },
    )
  }, [])
  const search = quickMessageSearch(draft)
  const suggestions = filterQuickMessages(quickMessages.data ?? [], search ?? '')
  const participantName = useParticipantName()
  const senderName = useSenderName()
  const replyName = reply && senderName(reply, '')
  const translation = useDraftTranslation({
    draftKey,
    draft,
    text: outgoing.text,
    input: textInput,
    disabled: sending,
  })
  const busy = sending || translation.translating
  const mention = useMentionMenu({
    input: textInput,
    text: draft,
    chosen,
    maxLength: 4096,
    disabled: busy || recording,
    onChange: (text, mentions) => {
      translation.edited(false)
      setDrafts((previous) => ({ ...previous, [draftKey]: text }))
      setDraftMentions((previous) => ({ ...previous, [draftKey]: mentions }))
    },
  })
  const menuOpen =
    !!sessionId && focused && !dismissed && search !== null && !recording && !busy && !mention.open
  const selected = suggestions.find((item) => item.id === highlighted) ?? suggestions[0]
  function insertQuickMessage(item: QuickMessage) {
    translation.forget()
    setDrafts((previous) => ({ ...previous, [draftKey]: item.message }))
    setDismissed(true)
    requestAnimationFrame(() => {
      textInput.current?.focus()
      textInput.current?.setSelectionRange(item.message.length, item.message.length)
    })
  }
  useEffect(() => {
    if (reply) textInput.current?.focus()
  }, [reply])
  const errorText = useErrorText()
  const [error, setError] = useState<{
    key: 'unconfirmed' | 'send' | 'files' | 'emoji' | 'translate'
    cause?: unknown
  } | null>(null)
  const fileInput = useRef<HTMLInputElement>(null)
  const sendLabel = translation.needed ? t('writing.translate') : t('composer.send')
  const blocked =
    disabled ||
    busy ||
    updatingSignature ||
    translation.waiting ||
    !draft.trim() ||
    outgoing.text.length > 4096
  async function submit() {
    if (blocked || recording || sendLock.current || translation.unread()) return
    sendLock.current = true
    setError(null)
    if (translation.needed) {
      try {
        await translation.start()
      } catch (cause) {
        setError({ key: 'translate', cause })
      } finally {
        sendLock.current = false
      }
      return
    }
    setSending(true)
    try {
      const sent = await onSend(
        outgoing.text,
        undefined,
        undefined,
        outgoing.mentions,
        translation.original,
      )
      if (sent) {
        setDrafts((previous) =>
          previous[draftKey] === draft ? { ...previous, [draftKey]: '' } : previous,
        )
      } else setError({ key: 'unconfirmed' })
    } catch (cause) {
      setError({ key: 'send', cause })
    } finally {
      sendLock.current = false
      setSending(false)
    }
  }
  return (
    <>
      <form
        className="relative z-10 shrink-0 border-0 bg-transparent px-3 pt-0 pb-3 md:px-4 md:pb-4"
        onSubmit={(event) => {
          event.preventDefault()
          void submit()
        }}
      >
        {error && (
          <p role="alert" className="mb-2 text-xs text-destructive">
            {error.key === 'translate' && `${t('writing.failed')} `}
            {error.key === 'files' && !maxFileSizeMb
              ? t('sizeLimitUnavailable')
              : errorText(
                  error.cause,
                  error.key === 'translate'
                    ? t('translation.tryLater')
                    : t(`composer.errors.${error.key}`, { max }),
                )}
          </p>
        )}
        {mention.menu}
        {menuOpen && (
          <QuickMessageMenu
            items={suggestions}
            selected={selected?.id ?? ''}
            onSelect={insertQuickMessage}
            onHighlight={setHighlighted}
            loading={quickMessages.isPending}
            error={quickMessages.error}
            onRetry={() => {
              void quickMessages.refetch()
            }}
            onActiveItemChange={updateMenuAria}
          />
        )}
        <div className="overflow-hidden rounded-lg border border-input bg-card shadow-md focus-within:ring-2 focus-within:ring-ring/50">
          {reply && (
            <div
              role="status"
              className="mx-3 mt-3 flex items-center gap-3 rounded-xl border-l-4 border-primary bg-muted px-3 py-2"
            >
              <div className="min-w-0 flex-1">
                <p className="text-xs font-semibold text-primary">
                  {reply.fromMe
                    ? t('composer.replyingToYou')
                    : replyName
                      ? t('composer.replyingTo', { name: replyName })
                      : t('composer.replyingToContact')}
                </p>
                <p className="truncate text-sm text-muted-foreground">
                  {mentionText(messagePreview(reply, tMessage), reply.mentions, participantName)}
                </p>
              </div>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={t('composer.cancelReply')}
                onClick={() => setReplies((previous) => ({ ...previous, [draftKey]: undefined }))}
              >
                <X aria-hidden="true" />
              </Button>
            </div>
          )}
          {!recording && translation.bar}
          {recording ? (
            <VoiceRecorder
              disabled={disabled}
              onSend={(file) => onSend('', file, true)}
              onClose={() => {
                setRecording(false)
                requestAnimationFrame(() => textInput.current?.focus())
              }}
            />
          ) : (
            <>
              <input
                ref={fileInput}
                type="file"
                multiple
                className="hidden"
                aria-label={t('composer.attachInput')}
                onChange={(event) => {
                  const selected = Array.from(event.target.files ?? [])
                  event.target.value = ''
                  setError(null)
                  if (!selected.length) return
                  if (onAttach(selected, draft, chosen))
                    setDrafts((previous) =>
                      previous[draftKey] === draft ? { ...previous, [draftKey]: '' } : previous,
                    )
                  else setError({ key: 'files' })
                }}
              />
              <Textarea
                ref={textInput}
                {...mention.aria}
                aria-label={t('composer.label')}
                placeholder={t('composer.placeholder')}
                rows={1}
                maxLength={4096}
                // A disabled field would lose the focus.
                readOnly={translation.translating}
                aria-busy={translation.translating}
                value={draft}
                onFocus={() => setFocused(true)}
                onBlur={() => {
                  setFocused(false)
                  mention.onBlur()
                }}
                onSelect={(event) => {
                  const { selectionStart, selectionEnd, value } = event.currentTarget
                  allSelected.current = selectionStart === 0 && selectionEnd === value.length
                  mention.onSelect(event)
                }}
                {...(menuOpen && {
                  'aria-expanded': true,
                  'aria-controls': menuAria?.listId,
                  'aria-activedescendant': menuAria?.optionId,
                })}
                onChange={(event) => {
                  setDismissed(false)
                  setHighlighted('')
                  mention.onType(event.target)
                  translation.edited(
                    allSelected.current || isAnotherText(draft, event.target.value),
                  )
                  allSelected.current = false
                  setDrafts((previous) => ({ ...previous, [draftKey]: event.target.value }))
                }}
                onKeyDown={(event) => {
                  if (event.nativeEvent.isComposing) return
                  if (
                    mention.onKeyDown(event) ||
                    (menuOpen &&
                      handleMenuKey(event, {
                        ids: suggestions.map((item) => item.id),
                        selected: selected?.id,
                        onHighlight: setHighlighted,
                        onDismiss: () => setDismissed(true),
                        onEnter: () => {
                          if (selected && !quickMessages.error) insertQuickMessage(selected)
                        },
                      }))
                  )
                    return
                  if (event.key === 'Enter' && !event.shiftKey && !event.nativeEvent.isComposing) {
                    event.preventDefault()
                    // A key that is held down must not send what nobody has read.
                    if (!event.repeat) void submit()
                  }
                }}
                className="max-h-36 min-h-12 resize-none rounded-none border-0 bg-transparent px-4 py-3 shadow-none focus-visible:ring-0 dark:bg-transparent"
              />
              <TooltipProvider>
                <div className="flex items-center gap-1 px-2 pb-2">
                  <EmojiMenu
                    key={draftKey}
                    disabled={busy || !!disabled}
                    onOpen={() => setDismissed(true)}
                    onSelect={(emoji) => {
                      const input = textInput.current
                      if (!input || busy || disabled) return
                      const result = insertEmoji(
                        draft,
                        emoji,
                        input.selectionStart,
                        input.selectionEnd,
                      )
                      if (!result) {
                        setError({ key: 'emoji' })
                        return
                      }
                      setError(null)
                      translation.edited(
                        input.selectionStart === 0 && input.selectionEnd === draft.length,
                      )
                      setDrafts((previous) => ({ ...previous, [draftKey]: result.value }))
                      requestAnimationFrame(() => {
                        input.setSelectionRange(result.cursor, result.cursor)
                      })
                    }}
                  />
                  <Tooltip>
                    <TooltipTrigger asChild>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-lg"
                        data-slot="composer-attach"
                        aria-label={t('composer.attach')}
                        disabled={busy || disabled || !maxFileSizeMb}
                        onClick={() => fileInput.current?.click()}
                      >
                        <Plus aria-hidden="true" />
                      </Button>
                    </TooltipTrigger>
                    <TooltipContent side="top">
                      {maxFileSizeMb
                        ? t('composer.attachHint', { max })
                        : mediaLimits.isError
                          ? t('composer.attachLimitUnavailable')
                          : t('composer.attachLimitLoading')}
                    </TooltipContent>
                  </Tooltip>
                  <Tooltip>
                    <TooltipTrigger asChild>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-lg"
                        aria-label={t('composer.record')}
                        disabled={busy || disabled || !maxFileSizeMb}
                        onClick={() => {
                          setError(null)
                          setRecording(true)
                        }}
                      >
                        <Mic aria-hidden="true" />
                      </Button>
                    </TooltipTrigger>
                    <TooltipContent side="top">{t('composer.recordHint')}</TooltipContent>
                  </Tooltip>
                  <Tooltip>
                    <TooltipTrigger asChild>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-lg"
                        aria-label={t('quickMessages.title')}
                        disabled={!sessionId}
                        onClick={() => {
                          if (sessionId) openManager(sessionId)
                        }}
                      >
                        <Zap aria-hidden="true" />
                      </Button>
                    </TooltipTrigger>
                    <TooltipContent side="top">{t('quickMessages.manage')}</TooltipContent>
                  </Tooltip>
                  {session && (
                    <Tooltip>
                      <TooltipTrigger asChild>
                        <div className="ml-1 flex min-w-0 items-center gap-2">
                          <Switch
                            id="chat-sign-message"
                            checked={session.config.signatureEnabled}
                            disabled={
                              sending ||
                              disabled ||
                              updatingSignature ||
                              !session.config.signatureName.trim()
                            }
                            onCheckedChange={(checked) => {
                              updateSession({
                                id: session.id,
                                req: { config: { signatureEnabled: checked } },
                              })
                            }}
                          />
                          <Label htmlFor="chat-sign-message" className="text-xs">
                            {t('composer.sign')}
                          </Label>
                        </div>
                      </TooltipTrigger>
                      <TooltipContent side="top">
                        {session.config.signatureName || t('composer.signHint')}
                      </TooltipContent>
                    </Tooltip>
                  )}
                  <Tooltip>
                    <TooltipTrigger asChild>
                      <Button
                        type="submit"
                        size="icon-lg"
                        className="ml-auto rounded-full"
                        disabled={blocked}
                        aria-label={sendLabel}
                      >
                        {busy ? (
                          <Loader2 aria-hidden="true" className="motion-safe:animate-spin" />
                        ) : translation.needed ? (
                          <Languages aria-hidden="true" />
                        ) : (
                          <ArrowUp aria-hidden="true" />
                        )}
                      </Button>
                    </TooltipTrigger>
                    <TooltipContent side="top">{sendLabel}</TooltipContent>
                  </Tooltip>
                </div>
              </TooltipProvider>
            </>
          )}
        </div>
        {(disabled || outgoing.text.length > 3600) && (
          <div className="mt-2 flex items-center justify-between gap-2 text-xs text-muted-foreground">
            {disabled && <span>{t('composer.unavailable')}</span>}
            {outgoing.text.length > 3600 && (
              <span className="ml-auto shrink-0 tabular-nums">{`${outgoing.text.length}/4096`}</span>
            )}
          </div>
        )}
      </form>
      <QuickMessageManager />
    </>
  )
}
