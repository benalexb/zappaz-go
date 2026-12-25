import { User } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { Button } from '@/components/ui/button'

export default function UserIcon() {
  const { t } = useTranslation('layout')
  return (
    <Button variant="outline" size="icon" asChild>
      <Link to="/account" aria-label={t('nav.account')}>
        <User />
      </Link>
    </Button>
  )
}
