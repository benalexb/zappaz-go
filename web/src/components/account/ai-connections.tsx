import { useAtomValue } from 'jotai'
import { PlusIcon } from 'lucide-react'
import { type MouseEvent, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useLocation, useNavigate } from 'react-router'
import {
  aiConnectionsAtom,
  deleteAiConnectionAtom,
  isFinishingOpenRouterAtom,
  startOpenRouterAtom,
  testAiConnectionAtom,
  updateAiConnectionAtom,
} from '@/atoms/ai-connections'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Skeleton } from '@/components/ui/skeleton'
import { Spinner } from '@/components/ui/spinner'
import { useErrorText } from '@/hooks/use-error-text'
import { type AiConnection, aiConnectionDetail, aiProviderName } from '@/lib/ai-connections'
import AiConnectionDialog from './ai-connection-dialog'

function AiConnectionRow({
  connection,
  onEdit,
  onRemove,
}: {
  connection: AiConnection
  onEdit: (event: MouseEvent<HTMLElement>) => void
  onRemove: (event: MouseEvent<HTMLElement>) => void
}) {
  const { t } = useTranslation('account')
  const update = useAtomValue(updateAiConnectionAtom)
  const test = useAtomValue(testAiConnectionAtom)
  const testing = test.isPending && test.variables.id === connection.id
  const { model, baseUrl, keyHint } = connection
  // Two connections can have the same provider, so its name alone does not tell the buttons apart.
  const name = { provider: aiProviderName(connection), model: aiConnectionDetail(connection) }

  return (
    <li className="flex flex-col gap-4 p-4 sm:flex-row sm:items-start sm:justify-between">
      <div className="min-w-0 space-y-1 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="font-medium">{name.provider}</h3>
          {connection.translates && <Badge variant="outline">{t('ai.translates')}</Badge>}
          {connection.transcribes && <Badge variant="outline">{t('ai.transcribes')}</Badge>}
        </div>
        <p className="break-all font-mono text-xs">{model}</p>
        {connection.transcriptionModel && (
          <p className="break-words text-muted-foreground">
            {t('ai.voiceModel')}{' '}
            <span className="break-all font-mono text-xs text-foreground">
              {connection.transcriptionModel}
            </span>
          </p>
        )}
        {baseUrl && <p className="break-all text-muted-foreground">{baseUrl}</p>}
        <p className="text-muted-foreground">
          {keyHint ? t('ai.keyEnding', { hint: keyHint }) : t('ai.keySaved')}
        </p>
        {connection.needsKey && (
          <p className="text-destructive">
            {t(connection.provider === 'openrouter' ? 'ai.needsKeyOpenRouter' : 'ai.needsKey')}
          </p>
        )}
      </div>
      <div className="flex shrink-0 flex-wrap gap-2 sm:max-w-md sm:justify-end">
        {!connection.translates && (
          <Button
            variant="outline"
            size="sm"
            disabled={update.isPending}
            aria-label={t('ai.useFor', name)}
            onClick={() => update.mutate({ id: connection.id, changes: { translates: true } })}
          >
            {t('ai.use')}
          </Button>
        )}
        {connection.transcriptionModel && !connection.transcribes && (
          <Button
            variant="outline"
            size="sm"
            disabled={update.isPending}
            aria-label={t('ai.useForVoiceFor', {
              ...name,
              model: aiConnectionDetail({ ...connection, model: connection.transcriptionModel }),
            })}
            onClick={() => update.mutate({ id: connection.id, changes: { transcribes: true } })}
          >
            {t('ai.useForVoice')}
          </Button>
        )}
        <Button
          variant="outline"
          size="sm"
          className="aria-disabled:pointer-events-none aria-disabled:opacity-50"
          disabled={connection.needsKey}
          // A disabled button would lose the focus during the test.
          aria-disabled={test.isPending}
          aria-label={testing ? undefined : t('ai.testFor', name)}
          onClick={() => {
            if (!test.isPending) test.mutate(connection)
          }}
        >
          {testing && <Spinner aria-hidden="true" />}
          {testing ? t('ai.testing') : t('ai.test')}
        </Button>
        <span role="status" className="sr-only">
          {testing && t('ai.testing')}
        </span>
        <Button variant="outline" size="sm" aria-label={t('ai.editFor', name)} onClick={onEdit}>
          {t('ai.edit')}
        </Button>
        <Button variant="outline" size="sm" aria-label={t('ai.removeFor', name)} onClick={onRemove}>
          {t('ai.remove')}
        </Button>
      </div>
    </li>
  )
}

function RemoveDialog({
  connection,
  onClose,
  onCloseAutoFocus,
}: {
  connection: AiConnection | null
  onClose: () => void
  onCloseAutoFocus: (event: Event) => void
}) {
  const { t } = useTranslation(['account', 'common'])
  const remove = useAtomValue(deleteAiConnectionAtom)
  return (
    <Dialog
      open={!!connection}
      onOpenChange={(open) => {
        if (!open && !remove.isPending) onClose()
      }}
    >
      <DialogContent onCloseAutoFocus={onCloseAutoFocus}>
        <DialogHeader>
          <DialogTitle>{t('ai.removeTitle')}</DialogTitle>
          <DialogDescription>
            {connection &&
              t('ai.removeConfirm', {
                provider: aiProviderName(connection),
                model: aiConnectionDetail(connection),
              })}
          </DialogDescription>
        </DialogHeader>
        {connection?.translates && <p className="text-sm">{t('ai.removeTranslates')}</p>}
        {connection?.transcribes && <p className="text-sm">{t('ai.removeTranscribes')}</p>}
        <DialogFooter>
          <Button variant="ghost" disabled={remove.isPending} onClick={onClose}>
            {t('common:cancel')}
          </Button>
          <Button
            variant="destructive"
            disabled={remove.isPending}
            onClick={async () => {
              if (!connection) return
              try {
                await remove.mutateAsync(connection.id)
                onClose()
              } catch {
                // The atom shows the error; the confirmation stays open.
              }
            }}
          >
            {remove.isPending ? t('ai.removing') : t('ai.remove')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** The AI providers that the person connected with their own keys. */
export default function AiConnections() {
  const { t } = useTranslation(['account', 'common'])
  const errorText = useErrorText()
  const connections = useAtomValue(aiConnectionsAtom)
  const start = useAtomValue(startOpenRouterAtom)
  const finishing = useAtomValue(isFinishingOpenRouterAtom)
  const leaving = start.isPending
  const returned = useLocation().state?.section === 'ai'
  const navigate = useNavigate()
  const title = useRef<HTMLHeadingElement>(null)
  // The section is far down the page, and what happens to OpenRouter is shown here.
  useEffect(() => {
    if (!returned) return
    title.current?.scrollIntoView({ block: 'start' })
    title.current?.focus({ preventScroll: true })
    // Otherwise every reload of the page would do this again.
    void navigate('/account', { replace: true })
  }, [returned, navigate])
  const [form, setForm] = useState<AiConnection | 'new' | null>(null)
  const [removing, setRemoving] = useState<AiConnection | null>(null)
  const addButton = useRef<HTMLButtonElement>(null)
  const opener = useRef<HTMLElement>(null)
  const openFrom = (event: MouseEvent<HTMLElement>) => {
    opener.current = event.currentTarget
  }
  // Without a trigger of its own, a dialog leaves the focus nowhere. The button of a removed connection is gone.
  const returnFocus = (event: Event) => {
    event.preventDefault()
    const target = opener.current?.isConnected ? opener.current : addButton.current
    target?.focus()
  }

  return (
    <section
      aria-labelledby="ai-title"
      aria-busy={connections.isPending}
      className="rounded-lg border bg-background p-4 sm:p-6"
    >
      <div className="mb-6 flex flex-wrap items-start justify-between gap-4">
        <div>
          <h2
            ref={title}
            id="ai-title"
            tabIndex={-1}
            className="scroll-mt-4 text-lg font-semibold outline-none"
          >
            {t('ai.title')}
          </h2>
          <p className="mt-1 text-sm text-muted-foreground">{t('ai.description')}</p>
        </div>
        {connections.data && (
          <div className="flex flex-wrap gap-2">
            <Button
              className="aria-disabled:pointer-events-none aria-disabled:opacity-50"
              // A disabled button would lose the focus.
              aria-disabled={leaving || finishing}
              aria-describedby="ai-openrouter-notice"
              onClick={() => {
                if (!leaving && !finishing) start.mutate()
              }}
            >
              {leaving && <Spinner aria-hidden="true" />}
              {leaving ? t('ai.openRouterOpening') : t('ai.openRouter')}
            </Button>
            <Button
              ref={addButton}
              variant="outline"
              onClick={(event) => {
                openFrom(event)
                setForm('new')
              }}
            >
              <PlusIcon aria-hidden="true" />
              {t('ai.add')}
            </Button>
          </div>
        )}
        {connections.data && (
          <p id="ai-openrouter-notice" className="w-full text-sm text-muted-foreground">
            {t('ai.openRouterNotice')}
          </p>
        )}
        <p role="status" className="flex w-full items-center gap-2 text-sm empty:hidden">
          {finishing && (
            <>
              <Spinner aria-hidden="true" />
              {t('ai.openRouterConnecting')}
            </>
          )}
        </p>
      </div>
      {connections.isPending ? (
        <div role="status" aria-label={t('ai.loading')}>
          <Skeleton className="h-20 w-full" />
        </div>
      ) : connections.isError ? (
        <div role="alert" className="space-y-3">
          <p className="text-sm">{errorText(connections.error, t('ai.loadFailed'))}</p>
          <Button variant="outline" onClick={() => void connections.refetch()}>
            {t('common:retry')}
          </Button>
        </div>
      ) : connections.data.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t('ai.empty')}</p>
      ) : (
        <>
          {!connections.data.some(({ translates }) => translates) && (
            <p role="status" className="mb-4 text-sm">
              {t('ai.noneTranslates')}
            </p>
          )}
          {!connections.data.some(({ transcribes }) => transcribes) && (
            <p role="status" className="mb-4 text-sm">
              {t('ai.noneTranscribes')}
            </p>
          )}
          <ul aria-labelledby="ai-title" className="divide-y rounded-lg border">
            {connections.data.map((connection) => (
              <AiConnectionRow
                key={connection.id}
                connection={connection}
                onEdit={(event) => {
                  openFrom(event)
                  setForm(connection)
                }}
                onRemove={(event) => {
                  openFrom(event)
                  setRemoving(connection)
                }}
              />
            ))}
          </ul>
        </>
      )}
      <AiConnectionDialog
        target={form}
        onClose={() => setForm(null)}
        onCloseAutoFocus={returnFocus}
      />
      <RemoveDialog
        connection={removing}
        onClose={() => setRemoving(null)}
        onCloseAutoFocus={returnFocus}
      />
    </section>
  )
}
