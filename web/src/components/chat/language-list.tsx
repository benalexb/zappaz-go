import { Check } from 'lucide-react'
import { type KeyboardEvent, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Command, CommandInput, CommandItem, CommandList } from '@/components/ui/command'
import { useFormat } from '@/hooks/use-format'
import { searchText } from '@/lib/chat/search-text'
import { commonLanguages, languageName, maxLanguageLength } from '@/lib/chat/translation'
import { cn } from '@/lib/utils'

/** The languages to pick from, and any other in the words of the person. `null` is the first entry. */
export default function LanguageList({
  label,
  first,
  current,
  onSelect,
  className,
}: {
  label: string
  first?: string
  current: string | null | undefined
  onSelect: (language: string | null) => void
  className?: string
}) {
  const { t, i18n } = useTranslation('chat')
  const format = useFormat()
  const [query, setQuery] = useState('')
  const openedAt = useRef(performance.now())
  /** Enter also opens the list, and a key that is held down or pressed twice must not pick the first language. */
  const ignoreEnter = (event: KeyboardEvent) => {
    if (event.key !== 'Enter') return
    if (!event.repeat && performance.now() - openedAt.current > 500) return
    event.preventDefault()
    event.stopPropagation()
  }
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
      value={language ?? 'first'}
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
    <Command
      shouldFilter={false}
      label={label}
      onKeyDownCapture={ignoreEnter}
      className={cn('h-auto', className)}
    >
      <CommandInput
        value={query}
        onValueChange={setQuery}
        maxLength={maxLanguageLength}
        placeholder={t('translation.search')}
        aria-label={t('translation.search')}
      />
      <CommandList className="max-h-52 p-1">
        {!search && first && item(null, first)}
        {!search && current && !commonLanguages.includes(current) && item(current, nameOf(current))}
        {options.map(({ language, names }) => item(language, names[0]))}
        {own && item(own, t('translation.custom', { language: own }))}
      </CommandList>
    </Command>
  )
}
