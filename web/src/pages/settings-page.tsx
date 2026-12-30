import { useAtomValue } from 'jotai'
import { useTranslation } from 'react-i18next'

import { userAtom } from '@/atoms/auth'
import AiConnections from '@/components/account/ai-connections'
import AppearanceSettings from '@/components/account/appearance-settings'
import LanguageSettings from '@/components/account/language-settings'
import PasswordForm from '@/components/account/password-form'
import ProfileForm from '@/components/account/profile-form'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'

export default function SettingsPage() {
  const { t } = useTranslation(['account', 'common'])
  const { data: user, isPending, isError, refetch } = useAtomValue(userAtom)

  if (isPending)
    return (
      <div role="status" aria-label={t('loading')} className="space-y-6">
        <Skeleton className="h-8 w-48" />
        <Skeleton className="h-72 w-full" />
      </div>
    )
  if (isError || !user)
    return (
      <div role="alert" className="space-y-4">
        <p className="text-sm text-muted-foreground">{t('loadFailed')}</p>
        <Button variant="outline" onClick={() => void refetch()}>
          {t('common:retry')}
        </Button>
      </div>
    )

  return (
    <div className="flex w-full flex-col gap-6">
      <header>
        <h1 className="text-2xl font-semibold tracking-tight">{t('title')}</h1>
        <p className="mt-1 text-sm text-muted-foreground">{t('description')}</p>
      </header>
      <section
        aria-labelledby="profile-title"
        className="rounded-lg border bg-background p-4 sm:p-6"
      >
        <div className="mb-6">
          <h2 id="profile-title" className="text-lg font-semibold">
            {t('profile.title')}
          </h2>
          <p className="mt-1 text-sm text-muted-foreground">{t('profile.description')}</p>
        </div>
        <ProfileForm key={user.id} user={user} />
      </section>
      <AppearanceSettings />
      <LanguageSettings />
      <AiConnections />
      <section
        aria-labelledby="password-title"
        className="rounded-lg border bg-background p-4 sm:p-6"
      >
        <div className="mb-6">
          <h2 id="password-title" className="text-lg font-semibold">
            {t('password.title')}
          </h2>
          <p className="mt-1 text-sm text-muted-foreground">{t('password.description')}</p>
        </div>
        <PasswordForm />
      </section>
    </div>
  )
}
