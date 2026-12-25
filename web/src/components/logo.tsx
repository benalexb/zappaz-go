import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'

export function Logo({ className, ...props }: React.ComponentProps<'img'>) {
  const { t } = useTranslation('ui')
  return (
    <>
      <img
        src="/logo-dark.webp"
        width={180}
        height={60}
        alt={t('logo')}
        className={cn('hidden dark:block', className)}
        {...props}
      />
      <img
        src="/logo-light.webp"
        width={180}
        height={60}
        alt={t('logo')}
        className={cn('block dark:hidden', className)}
        {...props}
      />
    </>
  )
}
