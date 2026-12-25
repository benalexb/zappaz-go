import { useTranslation } from 'react-i18next'
import SignInForm from '@/components/auth/sign-in-form'
import { LanguagePicker } from '@/components/language-picker'
import { Logo } from '@/components/logo'
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'

export default function SignInPage() {
  const { t } = useTranslation('auth')
  return (
    <div className="flex flex-col gap-6 w-full max-w-sm">
      <Card className="py-10 dark:bg-background/5 dark:border-secondary">
        <CardHeader className="flex flex-col items-center gap-2">
          <Logo className="h-8 mb-4" />
          <CardTitle className="text-center">
            <h1>{t('signIn.title')}</h1>
          </CardTitle>
          <CardDescription className="text-center">{t('signIn.description')}</CardDescription>
        </CardHeader>
        <CardContent>
          <SignInForm />
        </CardContent>
        <CardFooter className="justify-center">
          <LanguagePicker />
        </CardFooter>
      </Card>
    </div>
  )
}
