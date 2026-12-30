import { useAtomValue, useSetAtom } from 'jotai'
import { ChevronDown, Languages, Undo2 } from 'lucide-react'
import { type RefObject, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { isTemporaryReadError, selectedChatAtom } from '@/atoms/chat-cache'
import { chatTranslationSettingsAtom } from '@/atoms/chat-translation'
import {
  type ChatRef,
  changeTranslationAtom,
  forgetDraftTranslationAtom,
  restoreDraftAtom,
  suggestingLanguageAtom,
  suggestWritingLanguageAtom,
  translateDraftAtom,
  translatingDraftsAtom,
} from '@/atoms/chat-writing'
import { chatDraftTranslationsAtom } from '@/atoms/ui'
import { Button } from '@/components/ui/button'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { hasWords, languageName } from '@/lib/chat/translation'
import LanguageList from './language-list'

function WritingLanguage({
  chat,
  language,
  open,
  onOpenChange,
  disabled,
  input,
}: {
  chat: ChatRef
  language: string | null
  open: boolean
  onOpenChange: (open: boolean) => void
  disabled: boolean
  input: RefObject<HTMLTextAreaElement | null>
}) {
  const { t, i18n } = useTranslation('chat')
  const change = useSetAtom(changeTranslationAtom)
  const suggest = useSetAtom(suggestWritingLanguageAtom)
  const suggesting = useAtomValue(suggestingLanguageAtom).includes(
    `${chat.sessionId}/${chat.conversationId}`,
  )
  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      <PopoverTrigger asChild>
        <Button
          type="button"
          variant="ghost"
          size="xs"
          disabled={disabled}
          className="mx-2 mt-2 max-w-[calc(100%-1rem)] text-muted-foreground"
        >
          <Languages aria-hidden="true" />
          <span role="status" className="truncate">
            {suggesting
              ? t('writing.suggesting')
              : language
                ? t('writing.sendingIn', { language: languageName(language, i18n.language) })
                : t('writing.choose')}
          </span>
          <ChevronDown aria-hidden="true" />
        </Button>
      </PopoverTrigger>
      <PopoverContent
        align="start"
        collisionPadding={8}
        aria-label={t('writing.sendIn')}
        className="max-h-(--radix-popover-content-available-height) w-80 max-w-[calc(100vw-1.5rem)] overflow-y-auto p-0"
        onCloseAutoFocus={(event) => {
          // The person goes on writing.
          event.preventDefault()
          input.current?.focus()
        }}
      >
        <LanguageList
          label={t('writing.sendIn')}
          first={chat.group ? undefined : t('writing.suggest')}
          current={language ?? undefined}
          onSelect={(chosen) => {
            onOpenChange(false)
            void (chosen === null ? suggest(chat) : change(chat, { writingLanguage: chosen }))
          }}
        />
      </PopoverContent>
    </Popover>
  )
}

/** What the message box needs to show a translation of the draft before it is sent. */
export function useDraftTranslation({
  draftKey,
  draft,
  text,
  input,
  disabled,
}: {
  draftKey: string
  draft: string
  /** The draft as it would be sent. */
  text: string
  input: RefObject<HTMLTextAreaElement | null>
  disabled: boolean
}) {
  const { t, i18n } = useTranslation('chat')
  const selected = useAtomValue(selectedChatAtom)
  const settings = useAtomValue(chatTranslationSettingsAtom)
  const preview = useAtomValue(chatDraftTranslationsAtom)[draftKey]
  const translating = useAtomValue(translatingDraftsAtom).includes(draftKey)
  const translate = useSetAtom(translateDraftAtom)
  const restore = useSetAtom(restoreDraftAtom)
  const forget = useSetAtom(forgetDraftTranslationAtom)
  const [choosing, setChoosing] = useState(false)
  const chat: ChatRef | null =
    selected && `${selected.sessionId}/${selected.id}` === draftKey
      ? { sessionId: selected.sessionId, conversationId: selected.id, group: selected.isGroup }
      : null
  const { data, error } = settings
  const language = data?.writingLanguage ?? null
  const on = !!chat && !!data?.translateOutgoing
  // Nothing goes out untranslated because the settings are not here yet.
  const failed = !!chat && !data && !!error && isTemporaryReadError(error)
  const loading = !!chat && !data && settings.isFetching
  const nameOf = (tag: string) => languageName(tag, i18n.language)
  const focusEnd = () =>
    requestAnimationFrame(() => {
      const field = input.current
      field?.focus()
      field?.setSelectionRange(field.value.length, field.value.length)
    })

  return {
    preview,
    translating,
    waiting: failed || loading,
    /** Enter translates the draft and does not send it. */
    needed: on && !preview && hasWords(text),
    /** What the person typed, when something else is sent. */
    original: preview && preview.original !== draft ? preview.original : undefined,
    async start() {
      if (!chat) return
      if (!language) {
        setChoosing(true)
        return
      }
      await translate(chat, language)
      focusEnd()
    },
    forget: () => preview && forget(draftKey),
    /** A text that was in the right language already is not a translation, so an edit needs a new look. */
    edited: () => preview?.same && forget(draftKey),
    bar: preview ? (
      <div
        role="status"
        data-slot="draft-translation"
        className="mx-3 mt-3 flex items-start gap-3 rounded-xl border-l-4 border-primary bg-muted px-3 py-2"
      >
        <div className="min-w-0 flex-1">
          <p className="text-xs font-semibold text-primary">
            {t(preview.same ? 'writing.same' : 'writing.preview', {
              language: nameOf(preview.language),
            })}
          </p>
          {!preview.same && (
            <p className="mt-1 max-h-24 overflow-y-auto whitespace-pre-wrap text-sm break-words text-muted-foreground">
              <span className="sr-only">{t('writing.youTyped')} </span>
              {preview.original}
            </p>
          )}
          {text.length > 4096 && (
            <p className="mt-1 text-xs text-destructive">{t('writing.tooLong')}</p>
          )}
        </div>
        {!preview.same && (
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label={t('writing.back')}
            title={t('writing.back')}
            disabled={disabled}
            onClick={() => {
              restore(draftKey)
              focusEnd()
            }}
          >
            <Undo2 aria-hidden="true" />
          </Button>
        )}
      </div>
    ) : on ? (
      <WritingLanguage
        chat={chat}
        language={language}
        open={choosing}
        onOpenChange={setChoosing}
        disabled={disabled || translating}
        input={input}
      />
    ) : failed ? (
      <p role="status" className="px-4 pt-3 text-xs text-muted-foreground">
        {t('writing.settingsFailed')}
      </p>
    ) : null,
  }
}
