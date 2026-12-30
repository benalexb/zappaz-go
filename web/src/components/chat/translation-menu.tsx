import { useAtomValue } from 'jotai'
import { Check, Languages } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { aiConnectionsAtom } from '@/atoms/ai-connections'
import {
  chatTranslationSettingsAtom,
  updateChatTranslationSettingsAtom,
} from '@/atoms/chat-translation'
import { Button } from '@/components/ui/button'
import { Command, CommandInput, CommandItem, CommandList } from '@/components/ui/command'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Switch } from '@/components/ui/switch'
import { useFormat } from '@/hooks/use-format'
import { searchText } from '@/lib/chat/search-text'
import {
  commonLanguages,
  languageName,
  maxLanguageLength,
  type TranslationSettings,
} from '@/lib/chat/translation'
import type { ChatConversation } from '@/lib/chat/types'

function LanguagePicker({
  current,
  onSelect,
}: {
  current: string | null
  onSelect: (language: string | null) => void
}) {
  const { t, i18n } = useTranslation('chat')
  const format = useFormat()
  const [query, setQuery] = useState('')
  const nameOf = (language: string) => languageName(language, i18n.language)
  const search = searchText(query.trim())
  const options = commonLanguages
    .map((language) => ({ language, names: [nameOf(language), languageName(language, language)] }))
    .filter(({ names }) => names.some((name) => searchText(name).includes(search)))
    .sort((a, b) => format.compare(a.names[0], b.names[0]))
  // The words of the person, unless they are the name of a language in the list.
  const own =
    query.trim() && !options.some(({ names }) => names.some((name) => searchText(name) === search))
      ? query.trim()
      : null
  const item = (language: string | null, text: string) => (
    <CommandItem
      key={language ?? ''}
      value={language ?? 'interface'}
      aria-current={language === current ? 'true' : undefined}
      onSelect={() => {
        setQuery('')
        onSelect(language)
      }}
    >
      <span className="min-w-0 flex-1 truncate">{text}</span>
      {language === current && (
        <>
          <Check aria-hidden="true" />
          <span className="sr-only">{t('translation.current')}</span>
        </>
      )}
    </CommandItem>
  )
  return (
    <Command shouldFilter={false} label={t('translation.readIn')} className="h-auto border-t">
      <CommandInput
        value={query}
        onValueChange={setQuery}
        maxLength={maxLanguageLength}
        placeholder={t('translation.search')}
        aria-label={t('translation.search')}
      />
      <CommandList className="max-h-52 p-1">
        {!search && item(null, t('translation.interface', { language: nameOf(i18n.language) }))}
        {!search &&
          current !== null &&
          !commonLanguages.includes(current) &&
          item(current, current)}
        {options.map(({ language, names }) => item(language, names[0]))}
        {own && item(own, t('translation.custom', { language: own }))}
      </CommandList>
    </Command>
  )
}

function TranslationPanel({
  settings,
  onChange,
}: {
  settings: TranslationSettings
  onChange: (changes: Partial<TranslationSettings>) => void
}) {
  const { t } = useTranslation('chat')
  const id = useId()
  const connections = useAtomValue(aiConnectionsAtom)
  const missing = !!connections.data && !connections.data.some((item) => item.translates)
  const { translateIncoming: on, readingLanguage } = settings
  return (
    <>
      <div className="space-y-2 p-4">
        <div className="flex items-center justify-between gap-3">
          <label htmlFor={id} className="text-sm font-medium">
            {t('translation.incoming')}
          </label>
          <Switch
            id={id}
            checked={on}
            // Off is always possible.
            disabled={!on && (missing || connections.isPending)}
            aria-describedby={`${id}-hint`}
            onCheckedChange={(translateIncoming) => onChange({ translateIncoming })}
          />
        </div>
        <p id={`${id}-hint`} className="text-xs text-muted-foreground">
          {missing ? t('translation.connect') : t('translation.incomingHint')}
        </p>
        {missing && (
          <Button asChild variant="outline" size="sm">
            <Link to="/account">{t('translation.openAccount')}</Link>
          </Button>
        )}
      </div>
      <p className="px-4 pb-2 text-sm font-medium">{t('translation.readIn')}</p>
      <LanguagePicker
        current={readingLanguage}
        onSelect={(language) => onChange({ readingLanguage: language })}
      />
    </>
  )
}

export default function TranslationMenu({ conversation }: { conversation: ChatConversation }) {
  const { t, i18n } = useTranslation('chat')
  const settings = useAtomValue(chatTranslationSettingsAtom).data
  const update = useAtomValue(updateChatTranslationSettingsAtom)
  const language = languageName(settings?.readingLanguage ?? i18n.language, i18n.language)
  const on = !!settings?.translateIncoming
  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button
          variant={on ? 'secondary' : 'outline'}
          size="sm"
          disabled={!settings}
          aria-label={on ? t('translation.menuOn', { language }) : t('translation.menu')}
        >
          <Languages aria-hidden="true" className="size-3.5" />
          {on && <span className="hidden max-w-28 truncate lg:inline">{language}</span>}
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
              update.mutate({
                sessionId: conversation.sessionId,
                conversationId: conversation.id,
                changes,
              })
            }
          />
        )}
      </PopoverContent>
    </Popover>
  )
}
