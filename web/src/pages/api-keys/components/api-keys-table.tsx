import { useAtomValue } from 'jotai'
import { KeyRound, MoreHorizontal, Search, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { apiKeySessionsAtom, apiKeysAtom, revokeApiKeyAtom } from '@/atoms/api-keys'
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
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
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

export default function ApiKeysTable() {
  const errorText = useErrorText()
  const { t } = useTranslation(['apiKeys', 'common'])
  const format = useFormat()
  const keys = useAtomValue(apiKeysAtom)
  const sessions = useAtomValue(apiKeySessionsAtom)
  const revoke = useAtomValue(revokeApiKeyAtom)
  const [search, setSearch] = useState('')
  const [target, setTarget] = useState<{ id: string; name: string } | null>(null)
  const query = search.trim()
  const filtered = keys.data?.apiKeys.filter((key) => format.matches(key.name ?? '', query))
  const dateLabel = (value: string | Date | null | undefined, empty: string) =>
    value ? format.dateTime(value, { dateStyle: 'short', timeStyle: 'short' }) : empty

  return (
    <>
      <section
        aria-label={t('list.label')}
        className="min-w-0 overflow-hidden rounded-lg border bg-background"
      >
        <div className="border-b p-4">
          <div className="relative max-w-sm">
            <Search
              className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground"
              aria-hidden="true"
            />
            <Input
              aria-label={t('list.search')}
              placeholder={t('list.searchPlaceholder')}
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              className="pl-9"
            />
          </div>
        </div>
        {keys.isPending ? (
          <div role="status" aria-label={t('list.loading')} className="space-y-4 p-5">
            {[0, 1, 2].map((row) => (
              <Skeleton key={row} className="h-12 w-full" />
            ))}
          </div>
        ) : keys.isError ? (
          <div role="alert" className="space-y-3 p-6">
            <p className="text-sm">{errorText(keys.error, t('list.loadFailed'))}</p>
            <Button variant="outline" onClick={() => void keys.refetch()}>
              {t('common:retry')}
            </Button>
          </div>
        ) : (
          <>
            <Table aria-label={t('title')}>
              <TableHeader>
                <TableRow className="hover:bg-transparent">
                  <TableHead className="pl-5">{t('table.name')}</TableHead>
                  <TableHead>{t('table.access')}</TableHead>
                  <TableHead>{t('table.created')}</TableHead>
                  <TableHead>{t('table.expires')}</TableHead>
                  <TableHead>{t('table.lastUsed')}</TableHead>
                  <TableHead>{t('table.status')}</TableHead>
                  <TableHead className="w-14 pr-4">
                    <span className="sr-only">{t('table.actions')}</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {!filtered?.length ? (
                  <TableRow>
                    <TableCell colSpan={7} className="h-44 text-center">
                      <KeyRound
                        className="mx-auto mb-3 size-6 text-muted-foreground"
                        aria-hidden="true"
                      />
                      <p className="font-medium">{query ? t('list.notFound') : t('list.empty')}</p>
                      <p className="mt-1 text-sm text-muted-foreground">
                        {query ? t('list.notFoundDescription') : t('list.emptyDescription')}
                      </p>
                    </TableCell>
                  </TableRow>
                ) : (
                  filtered.map((key) => {
                    const expired =
                      !!key.expiresAt && new Date(key.expiresAt).getTime() <= Date.now()
                    const inactive = expired || !key.enabled
                    return (
                      <TableRow key={key.id}>
                        <TableCell className="max-w-72 py-5 pl-5">
                          <p className="truncate font-medium" title={key.name ?? undefined}>
                            {key.name}
                          </p>
                          <code className="mt-1 block text-xs text-muted-foreground">
                            {`${key.start}…`}
                          </code>
                        </TableCell>
                        <TableCell>
                          {key.permissions?.global?.includes('sessions')
                            ? t('global')
                            : key.permissions?.sessions?.[0]
                              ? (sessions.data?.find(
                                  (session) => session.id === key.permissions?.sessions?.[0],
                                )?.displayName ?? t('table.sessionUnavailable'))
                              : t('table.noAccess')}
                        </TableCell>
                        <TableCell className="text-muted-foreground">
                          {dateLabel(key.createdAt, '—')}
                        </TableCell>
                        <TableCell className="text-muted-foreground">
                          {dateLabel(key.expiresAt, t('noExpiration'))}
                        </TableCell>
                        <TableCell className="text-muted-foreground">
                          {dateLabel(key.lastRequest, t('table.neverUsed'))}
                        </TableCell>
                        <TableCell>
                          <Badge variant={inactive ? 'secondary' : 'outline'}>
                            {expired
                              ? t('status.expired')
                              : key.enabled
                                ? t('status.active')
                                : t('status.disabled')}
                          </Badge>
                        </TableCell>
                        <TableCell className="pr-4 text-right">
                          <DropdownMenu>
                            <DropdownMenuTrigger asChild>
                              <Button
                                variant="ghost"
                                size="icon"
                                aria-label={t('table.actionsFor', { name: key.name })}
                                disabled={revoke.isPending}
                              >
                                <MoreHorizontal aria-hidden="true" />
                              </Button>
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="end">
                              <DropdownMenuItem
                                variant="destructive"
                                onSelect={() =>
                                  setTarget({ id: key.id, name: key.name ?? t('table.unnamed') })
                                }
                              >
                                <Trash2 aria-hidden="true" />
                                {t('revoke.action')}
                              </DropdownMenuItem>
                            </DropdownMenuContent>
                          </DropdownMenu>
                        </TableCell>
                      </TableRow>
                    )
                  })
                )}
              </TableBody>
            </Table>
            <div className="border-t px-5 py-3 text-xs text-muted-foreground" role="status">
              {query
                ? t('list.countFound', {
                    shown: filtered?.length,
                    count: keys.data.apiKeys.length,
                  })
                : t('list.count', { count: keys.data.apiKeys.length })}
            </div>
          </>
        )}
      </section>
      <Dialog
        open={!!target}
        onOpenChange={(open) => {
          if (!open && !revoke.isPending) setTarget(null)
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('revoke.title')}</DialogTitle>
            <DialogDescription>{t('revoke.confirm', { name: target?.name })}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="ghost" disabled={revoke.isPending} onClick={() => setTarget(null)}>
              {t('common:cancel')}
            </Button>
            <Button
              variant="destructive"
              disabled={revoke.isPending}
              onClick={async () => {
                if (!target) return
                try {
                  await revoke.mutateAsync(target.id)
                  setTarget(null)
                } catch {
                  // The atom shows the error; the confirmation stays open.
                }
              }}
            >
              {revoke.isPending ? t('revoke.busy') : t('revoke.action')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  )
}
