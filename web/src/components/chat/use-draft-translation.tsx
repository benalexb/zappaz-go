import { useAtomValue, useSetAtom } from 'jotai'
import { ChevronDown, Languages, Undo2 } from 'lucide-react'
import { type RefObject, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { selectedChatAtom } from '@/atoms/chat-cache'
import { chatTranslationSettingsAtom } from '@/atoms/chat-translation'
import {
  type ChatRef,
  cancelDraftAtom,
  changeTranslationAtom,
  forgetDraftTranslationAtom,
  restoreDraftAtom,
  savingWritingAtom,
  suggestingLanguageAtom,
  suggestWritingLanguageAtom,
  translateDraftAtom,
  translatingDraftsAtom,
} from '@/atoms/chat-writing'
import { chatDraftTranslationsAtom } from '@/atoms/ui'
import { Button } from '@/components/ui/button'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { hasWords, isAnotherText, languageInText } from '@/lib/chat/translation'
import LanguageList from './language-list'

/** Shorter than anybody needs to read a translation. A press of Enter in this time was not meant for it. */
const unreadTime = 500

function WritingLanguage({
  chat,
  language,
  open,
  onOpenChange,
  disabled,
  onCancel,
  input,
}: {
  chat: ChatRef
  language: string | null
  open: boolean
  onOpenChange: (open: boolean) => void
  disabled: boolean
  /** Only while the draft is being translated. */
  onCancel?: () => void
  input: RefObject<HTMLTextAreaElement | null>
}) {
  const { t, i18n } = useTranslation(['chat', 'common'])
  const change = useSetAtom(changeTranslationAtom)
  const suggest = useSetAtom(suggestWritingLanguageAtom)
  const suggesting = useAtomValue(suggestingLanguageAtom).includes(
    `${chat.sessionId}/${chat.conversationId}`,
  )
  const clickedOutside = useRef(false)
  const label = suggesting
    ? t('writing.suggesting')
    : language
      ? t('writing.sendingIn', { language: languageInText(language, i18n.language) })
      : t('writing.choose')
  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      <div className="mx-2 mt-2 flex items-center gap-1 text-muted-foreground">
        <PopoverTrigger asChild>
          <Button
            type="button"
            variant="ghost"
            size="xs"
            disabled={disabled}
            className="min-w-0 shrink"
          >
            <Languages aria-hidden="true" />
            <span className="truncate">{label}</span>
            <ChevronDown aria-hidden="true" />
          </Button>
        </PopoverTrigger>
        {onCancel && (
          <Button type="button" variant="outline" size="xs" onClick={onCancel}>
            {t('common:cancel')}
          </Button>
        )}
        {/* A button has no name while its text is a status. */}
        <span role="status" className="sr-only">
          {label}
        </span>
      </div>
      <PopoverContent
        align="start"
        collisionPadding={8}
        aria-label={t('writing.sendIn')}
        className="max-h-(--radix-popover-content-available-height) w-80 max-w-[calc(100vw-1.5rem)] overflow-y-auto p-0"
        onInteractOutside={() => {
          clickedOutside.current = true
        }}
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          // The person goes on writing, unless they clicked somewhere else.
          if (!clickedOutside.current) input.current?.focus()
          clickedOutside.current = false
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
  const translations = useAtomValue(chatDraftTranslationsAtom)
  const stored = translations[draftKey]
  // A text that was in the right language already is not a translation, so any change of it needs a new look.
  const changed =
    !!stored && (stored.same ? stored.text !== draft : isAnotherText(stored.text, draft))
  const preview = draft && !changed ? stored : undefined
  const translating = useAtomValue(translatingDraftsAtom).includes(draftKey)
  const saving = useAtomValue(savingWritingAtom).includes(draftKey)
  const translate = useSetAtom(translateDraftAtom)
  const cancel = useSetAtom(cancelDraftAtom)
  const restore = useSetAtom(restoreDraftAtom)
  const forget = useSetAtom(forgetDraftTranslationAtom)
  const [choosing, setChoosing] = useState(false)
  const chat: ChatRef | null =
    selected && `${selected.sessionId}/${selected.id}` === draftKey
      ? { sessionId: selected.sessionId, conversationId: selected.id, group: selected.isGroup }
      : null
  const { data } = settings
  const language = data?.writingLanguage ?? null
  const on = !!chat && !!data?.translateOutgoing
  // Nothing goes out untranslated because the settings are not here yet.
  const [untranslated, setUntranslated] = useState(false)
  const unknown = !!chat && data === undefined && !untranslated
  const [slow, setSlow] = useState(false)
  useEffect(() => {
    if (!unknown) return
    const timer = setTimeout(() => setSlow(true), 2000)
    return () => {
      clearTimeout(timer)
      setSlow(false)
    }
  }, [unknown])
  const nameOf = (tag: string) => languageInText(tag, i18n.language)
  const focusEnd = () =>
    requestAnimationFrame(() => {
      const field = input.current
      const { activeElement } = document
      // The person can be typing somewhere else by now, such as in the search.
      if (!field || (activeElement !== document.body && !field.form?.contains(activeElement)))
        return
      field.focus()
      field.setSelectionRange(field.value.length, field.value.length)
    })

  // The language can also change in another tab. A translation into the old one is of no use.
  const outdated =
    !!preview && !!data && (!data.translateOutgoing || data.writingLanguage !== preview.language)
  useEffect(() => {
    // A message that is on its way keeps its text.
    if (outdated && !disabled) restore(draftKey)
  }, [outdated, disabled, restore, draftKey])

  const unreadUntil = useRef(0)
  useLayoutEffect(() => {
    if (preview) unreadUntil.current = performance.now() + unreadTime
  }, [preview])

  return {
    preview,
    translating,
    /** It is not known yet whether the draft has to be translated, or into what. */
    waiting: unknown || saving || outdated,
    /** A press of Enter that came too early to be about the translation. Another one soon after it is not, either. */
    unread() {
      const now = performance.now()
      if (!preview || now >= unreadUntil.current) return false
      unreadUntil.current = now + unreadTime
      return true
    },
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
    bar: unknown ? (
      (slow || settings.errorUpdateCount > 0) && (
        <div className="mx-4 mt-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
          <p role="status">{t('writing.settingsFailed')}</p>
          <Button type="button" variant="outline" size="xs" onClick={() => setUntranslated(true)}>
            {t('writing.sendUntranslated')}
          </Button>
        </div>
      )
    ) : preview ? (
      <div
        role="status"
        data-slot="draft-translation"
        className="mx-3 mt-3 flex items-start gap-3 rounded-xl border-l-4 border-primary bg-muted px-3 py-2"
      >
        <div className="min-w-0 flex-1">
          <p className="text-xs font-semibold">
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
        disabled={disabled || translating || saving}
        onCancel={translating ? () => cancel(draftKey) : undefined}
        input={input}
      />
    ) : null,
  }
}
