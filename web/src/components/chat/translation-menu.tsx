import { useAtomValue, useSetAtom } from 'jotai'
import { Languages } from 'lucide-react'
import { useId } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { aiConnectionsAtom } from '@/atoms/ai-connections'
import { chatTranslationSettingsAtom } from '@/atoms/chat-translation'
import { changeTranslationAtom } from '@/atoms/chat-writing'
import { Button } from '@/components/ui/button'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Switch } from '@/components/ui/switch'
import {
  languageInText,
  languageName,
  type TranslationChanges,
  type TranslationSettings,
} from '@/lib/chat/translation'
import type { ChatConversation } from '@/lib/chat/types'
import LanguageList from './language-list'

function TranslationSwitch({
  label,
  hint,
  checked,
  disabled,
  onChange,
}: {
  label: string
  hint: string
  checked: boolean
  disabled: boolean
  onChange: (checked: boolean) => void
}) {
  const id = useId()
  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between gap-3">
        <label htmlFor={id} className="text-sm font-medium">
          {label}
        </label>
        <Switch
          id={id}
          checked={checked}
          // Off is always possible.
          disabled={!checked && disabled}
          aria-describedby={`${id}-hint`}
          onCheckedChange={onChange}
        />
      </div>
      <p id={`${id}-hint`} className="text-xs text-muted-foreground">
        {hint}
      </p>
    </div>
  )
}

function TranslationPanel({
  settings,
  onChange,
}: {
  settings: TranslationSettings
  onChange: (changes: TranslationChanges) => void
}) {
  const { t, i18n } = useTranslation('chat')
  const connections = useAtomValue(aiConnectionsAtom)
  const missing = !!connections.data && !connections.data.some((item) => item.translates)
  const disabled = missing || connections.isPending
  return (
    <>
      <div className="space-y-4 p-4">
        {missing && (
          <div className="space-y-2">
            <p className="text-xs text-muted-foreground">{t('translation.connect')}</p>
            <Button asChild variant="outline" size="sm">
              <Link to="/account">{t('translation.openAccount')}</Link>
            </Button>
          </div>
        )}
        <TranslationSwitch
          label={t('writing.switch')}
          hint={t('writing.hint')}
          checked={settings.translateOutgoing}
          disabled={disabled}
          onChange={(translateOutgoing) => onChange({ translateOutgoing })}
        />
        <TranslationSwitch
          label={t('translation.incoming')}
          hint={t('translation.incomingHint')}
          checked={settings.translateIncoming}
          disabled={disabled}
          onChange={(translateIncoming) => onChange({ translateIncoming })}
        />
      </div>
      <p className="px-4 pb-2 text-sm font-medium">{t('translation.readIn')}</p>
      <LanguageList
        label={t('translation.readIn')}
        first={t('translation.interface', { language: languageName(i18n.language, i18n.language) })}
        current={settings.readingLanguage}
        onSelect={(language) => onChange({ readingLanguage: language })}
        className="border-t"
      />
    </>
  )
}

export default function TranslationMenu({ conversation }: { conversation: ChatConversation }) {
  const { t, i18n } = useTranslation('chat')
  const settings = useAtomValue(chatTranslationSettingsAtom).data
  const change = useSetAtom(changeTranslationAtom)
  const language = settings?.readingLanguage ?? i18n.language
  const incoming = !!settings?.translateIncoming
  const outgoing = !!settings?.translateOutgoing
  const label = incoming
    ? t(outgoing ? 'translation.menuBoth' : 'translation.menuOn', {
        language: languageInText(language, i18n.language),
      })
    : t(outgoing ? 'translation.menuWriting' : 'translation.menu')
  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button
          variant={incoming || outgoing ? 'secondary' : 'outline'}
          size="sm"
          disabled={!settings}
          aria-label={label}
        >
          <Languages aria-hidden="true" className="size-3.5" />
          {incoming && (
            <span className="hidden max-w-28 truncate lg:inline">
              {languageName(language, i18n.language)}
            </span>
          )}
        </Button>
      </PopoverTrigger>
      <PopoverContent
        align="end"
        collisionPadding={8}
        aria-label={t('translation.menu')}
        className="max-h-(--radix-popover-content-available-height) w-80 max-w-[calc(100vw-1.5rem)] overflow-y-auto p-0"
      >
        {settings && (
          <TranslationPanel
            settings={settings}
            onChange={(changes) =>
              void change(
                {
                  sessionId: conversation.sessionId,
                  conversationId: conversation.id,
                  group: conversation.isGroup,
                },
                changes,
              )
            }
          />
        )}
      </PopoverContent>
    </Popover>
  )
}
