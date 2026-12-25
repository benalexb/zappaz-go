import { useTranslation } from 'react-i18next'
import { LanguagePicker } from '@/components/language-picker'

export default function LanguageSettings() {
  const { t } = useTranslation(['account', 'common'])
  return (
    <section
      aria-labelledby="language-title"
      className="rounded-lg border bg-background p-4 sm:p-6"
    >
      <div className="mb-6">
        <h2 id="language-title" className="text-lg font-semibold">
          {t('common:language.label')}
        </h2>
        <p className="mt-1 text-sm text-muted-foreground">{t('language.description')}</p>
      </div>
      <LanguagePicker className="w-full sm:max-w-md" />
    </section>
  )
}
