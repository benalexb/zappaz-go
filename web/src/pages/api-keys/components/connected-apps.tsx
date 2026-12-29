import { useAtomValue } from 'jotai'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { deleteOAuthConnectionAtom, oauthConnectionsAtom } from '@/atoms/oauth'
import { Button } from '@/components/ui/button'
import CopyButton from '@/components/ui/CopyButton'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { useErrorText } from '@/hooks/use-error-text'
import { useFormat } from '@/hooks/use-format'
import type { OAuthConnection } from '@/lib/auth-client'
import { sessionName } from '@/lib/session-name'

/** The apps that signed in through OAuth. */
export default function ConnectedApps() {
  const { t } = useTranslation(['apiKeys', 'common'])
  const errorText = useErrorText()
  const format = useFormat()
  const connections = useAtomValue(oauthConnectionsAtom)
  const disconnect = useAtomValue(deleteOAuthConnectionAtom)
  const [target, setTarget] = useState<OAuthConnection | null>(null)
  const endpoint = `${window.location.origin}/mcp`
  const dateLabel = (value: string) =>
    format.dateTime(value, { dateStyle: 'short', timeStyle: 'short' })

  return (
    <>
      <div>
        <h2 className="text-lg font-semibold tracking-tight">{t('connected.title')}</h2>
        <p className="mt-1 text-sm text-muted-foreground">{t('connected.description')}</p>
        <div className="mt-2 flex items-center gap-2">
          <code className="min-w-0 break-all text-sm">{endpoint}</code>
          <CopyButton copyValue={endpoint} variant="ghost" />
        </div>
      </div>
      <section
        aria-label={t('connected.title')}
        className="min-w-0 overflow-hidden rounded-lg border bg-background"
      >
        {connections.isPending ? (
          <div role="status" aria-label={t('connected.loading')} className="p-5">
            <Skeleton className="h-12 w-full" />
          </div>
        ) : connections.isError ? (
          <div role="alert" className="space-y-3 p-6">
            <p className="text-sm">{errorText(connections.error, t('connected.loadFailed'))}</p>
            <Button variant="outline" onClick={() => void connections.refetch()}>
              {t('common:retry')}
            </Button>
          </div>
        ) : connections.data.length === 0 ? (
          <p className="p-6 text-center text-sm text-muted-foreground">{t('connected.empty')}</p>
        ) : (
          <Table aria-label={t('connected.title')}>
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead className="pl-5">{t('connected.app')}</TableHead>
                <TableHead>{t('connected.session')}</TableHead>
                <TableHead>{t('connected.created')}</TableHead>
                <TableHead>{t('connected.lastUsed')}</TableHead>
                <TableHead className="pr-4">
                  <span className="sr-only">{t('connected.actions')}</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {connections.data.map((connection) => (
                <TableRow key={connection.id}>
                  <TableCell className="py-4 pl-5 font-medium">{connection.app.name}</TableCell>
                  <TableCell className="max-w-72 truncate" title={sessionName(connection)}>
                    {sessionName(connection)}
                  </TableCell>
                  <TableCell className="text-muted-foreground">
                    {dateLabel(connection.createdAt)}
                  </TableCell>
                  <TableCell className="text-muted-foreground">
                    {dateLabel(connection.lastUsedAt)}
                  </TableCell>
                  <TableCell className="pr-4 text-right">
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={disconnect.isPending}
                      aria-label={t('connected.disconnectFor', {
                        app: connection.app.name,
                        session: sessionName(connection),
                      })}
                      onClick={() => setTarget(connection)}
                    >
                      {t('connected.disconnect')}
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </section>
      <Dialog
        open={!!target}
        onOpenChange={(open) => {
          if (!open && !disconnect.isPending) setTarget(null)
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('connected.confirmTitle')}</DialogTitle>
            <DialogDescription>
              {target &&
                t('connected.confirm', { app: target.app.name, session: sessionName(target) })}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="ghost" disabled={disconnect.isPending} onClick={() => setTarget(null)}>
              {t('common:cancel')}
            </Button>
            <Button
              variant="destructive"
              disabled={disconnect.isPending}
              onClick={async () => {
                if (!target) return
                try {
                  await disconnect.mutateAsync(target.id)
                  setTarget(null)
                } catch {
                  // The atom shows the error; the confirmation stays open.
                }
              }}
            >
              {disconnect.isPending ? t('connected.busy') : t('connected.disconnect')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  )
}
