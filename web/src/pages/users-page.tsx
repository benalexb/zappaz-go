import { useTranslation } from 'react-i18next'
import UsersTable from '@/components/users/UsersTable'

export default function UsersPage() {
  const { t } = useTranslation('users')
  return (
    <div className="flex w-full flex-col gap-6">
      <header>
        <h1 className="text-2xl font-semibold tracking-tight">{t('title')}</h1>
        <p className="mt-1 text-sm text-muted-foreground">{t('description')}</p>
      </header>
      <UsersTable />
    </div>
  )
}
