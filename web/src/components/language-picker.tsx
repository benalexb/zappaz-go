import { useAtomValue, useSetAtom } from 'jotai'
import { LanguagesIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { requestedLocaleAtom, selectLocaleAtom } from '@/atoms/locale'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { type Locale, locales } from '@/i18n/locales'
import { cn } from '@/lib/utils'

export function LanguagePicker({ className }: { className?: string }) {
  const { t, i18n } = useTranslation()
  const requested = useAtomValue(requestedLocaleAtom)
  const select = useSetAtom(selectLocaleAtom)

  return (
    <Select
      value={requested ?? i18n.language}
      onValueChange={(locale) => void select(locale as Locale)}
    >
      <SelectTrigger
        aria-label={t('language.label')}
        aria-busy={requested !== null}
        className={cn('*:data-[slot=select-value]:flex-1', className)}
      >
        <LanguagesIcon aria-hidden="true" />
        <SelectValue />
      </SelectTrigger>
      <SelectContent position="popper">
        {locales.map((locale) => (
          <SelectItem key={locale.id} value={locale.id} lang={locale.id}>
            {locale.name}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
