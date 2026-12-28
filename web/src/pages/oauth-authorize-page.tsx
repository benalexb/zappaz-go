import { useAtomValue } from 'jotai'
import { useEffect, useState } from 'react'
import { Trans, useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { logoutAtom } from '@/atoms/auth'
import { answerOAuthRequestAtom, oauthRequestAtom } from '@/atoms/oauth'
import SignInForm from '@/components/auth/sign-in-form'
import { LanguagePicker } from '@/components/language-picker'
import { Logo } from '@/components/logo'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Spinner } from '@/components/ui/spinner'
import { useErrorText } from '@/hooks/use-error-text'
import { isRefused } from '@/lib/api-error'
import type { OAuthRequest } from '@/lib/auth-client'
import { sessionName } from '@/lib/session-name'

const guide = 'https://github.com/benalexb/zappaz-go/blob/main/docs/mcp.md'

type Asked = Extract<OAuthRequest, { app: unknown }>

/** Where ChatGPT or Claude sends a person to allow it to use one of their WhatsApp sessions. */
export default function OAuthAuthorizePage() {
  const { t } = useTranslation(['auth', 'common'])
  const errorText = useErrorText()
  const request = useAtomValue(oauthRequestAtom)
  const redirectTo = request.data?.redirectTo

  useEffect(() => {
    if (redirectTo) window.location.assign(redirectTo)
  }, [redirectTo])

  if (request.isError)
    return (
      <Frame>
        <div role="alert" className="space-y-4 text-center text-sm">
          <p>{errorText(request.error, t('oauth.loadFailed'))}</p>
          {isRefused(request.error) ? (
            <a className="inline-block underline underline-offset-4" href={guide}>
              {t('oauth.guide')}
            </a>
          ) : (
            <Button variant="outline" onClick={() => void request.refetch()}>
              {t('common:retry')}
            </Button>
          )}
        </div>
      </Frame>
    )
  if (!request.data || request.data.redirectTo !== undefined)
    return (
      <Frame>
        <Spinner className="mx-auto size-6" aria-label={t('oauth.loading')} />
      </Frame>
    )
  const { app, user } = request.data
  return (
    <Frame
      title={t('oauth.title', { app: app.name })}
      description={
        <Trans
          t={t}
          i18nKey="oauth.from"
          values={{ app: app.name, host: app.host }}
          components={{ strong: <strong className="text-foreground" /> }}
        />
      }
    >
      {user ? (
        <Consent request={request.data} email={user.email} />
      ) : (
        <div className="space-y-6">
          <p className="text-center text-sm">{t('oauth.signIn')}</p>
          <SignInForm onSignedIn={() => void request.refetch()} />
        </div>
      )}
    </Frame>
  )
}

function Frame({
  title,
  description,
  children,
}: {
  title?: string
  description?: React.ReactNode
  children: React.ReactNode
}) {
  return (
    <Card className="w-full py-8 dark:border-secondary dark:bg-background/5">
      <CardHeader className="flex flex-col items-center gap-2">
        <Logo className="mb-2 h-8" />
        {title && (
          <CardTitle className="text-center">
            <h1>{title}</h1>
          </CardTitle>
        )}
        {description && <CardDescription className="text-center">{description}</CardDescription>}
      </CardHeader>
      <CardContent>{children}</CardContent>
      <CardFooter className="justify-center">
        <LanguagePicker />
      </CardFooter>
    </Card>
  )
}

function Consent({ request, email }: { request: Asked; email: string }) {
  const { t } = useTranslation('auth')
  const answer = useAtomValue(answerOAuthRequestAtom)
  const logout = useAtomValue(logoutAtom)
  const { sessions } = request
  const app = request.app.name
  const [picked, setPicked] = useState('')
  // With several sessions the person has to choose: the wrong one would share the wrong chats.
  const sessionId = sessions.length === 1 ? sessions[0].id : picked
  // After an answer the browser is on its way to the app.
  const busy = answer.isPending || answer.isSuccess || logout.isPending

  return (
    <div className="space-y-5 text-sm" aria-busy={busy}>
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
        <p className="min-w-0 break-words">
          <Trans
            t={t}
            i18nKey="oauth.account"
            values={{ email }}
            components={{ strong: <strong /> }}
          />
        </p>
        <Button
          variant="link"
          className="h-auto p-0"
          disabled={busy}
          onClick={() => logout.mutate(window.location.pathname + window.location.search)}
        >
          {t('oauth.otherAccount')}
        </Button>
      </div>
      {sessions.length === 0 ? (
        <div role="alert" className="space-y-2">
          <p>{t('oauth.noSessions')}</p>
          <Link className="underline underline-offset-4" to="/sessions">
            {t('oauth.openSessions')}
          </Link>
        </div>
      ) : (
        <>
          <div className="space-y-2">
            <Label htmlFor="oauth-session">{t('oauth.session')}</Label>
            <Select value={sessionId} onValueChange={setPicked} disabled={busy}>
              <SelectTrigger
                id="oauth-session"
                className="w-full min-w-0 overflow-hidden [&_[data-slot=select-value]]:min-w-0"
              >
                <SelectValue placeholder={t('oauth.sessionPlaceholder')} />
              </SelectTrigger>
              <SelectContent
                position="popper"
                className="max-w-[var(--radix-select-trigger-width)]"
              >
                {sessions.map((session) => (
                  <SelectItem
                    key={session.id}
                    value={session.id}
                    className="[&>span:last-child]:min-w-0"
                  >
                    <span className="block truncate">{sessionName(session)}</span>
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="space-y-2">
            <p className="font-medium">{t('oauth.can', { app })}</p>
            <ul className="list-disc space-y-1 pl-5">
              <li>{t('oauth.read')}</li>
              <li>{t('oauth.send')}</li>
              <li>{t('oauth.manage')}</li>
            </ul>
          </div>
          <p className="text-muted-foreground">
            {t('oauth.data', { app, company: request.app.company })}
          </p>
          <p className="font-medium">{t('oauth.warning', { app })}</p>
        </>
      )}
      <div className="flex flex-col gap-2">
        {sessions.length > 0 && (
          <Button
            disabled={busy || !sessionId}
            onClick={() => answer.mutate({ sessionId, allow: true })}
          >
            {answer.isSuccess ? t('oauth.leaving', { app }) : t('oauth.allow')}
          </Button>
        )}
        <Button
          variant="outline"
          disabled={busy}
          onClick={() => answer.mutate({ sessionId: '', allow: false })}
        >
          {t('oauth.deny')}
        </Button>
      </div>
    </div>
  )
}
