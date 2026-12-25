import { zodResolver } from '@hookform/resolvers/zod'
import { useAtomValue } from 'jotai'
import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'
import { apiKeySessionsAtom, createApiKeyAtom } from '@/atoms/api-keys'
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
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { t } from '@/i18n'

const expirations = [
  { value: '3600', label: 'create.hours', count: 1 },
  { value: '86400', label: 'create.days', count: 1 },
  { value: '604800', label: 'create.days', count: 7 },
  { value: '2592000', label: 'create.days', count: 30 },
  { value: '7776000', label: 'create.days', count: 90 },
  { value: '15552000', label: 'create.days', count: 180 },
  { value: '31536000', label: 'create.years', count: 1 },
] as const
const schema = z.object({
  scope: z.string().min(1, { error: () => t('apiKeys:create.accessRequired') }),
  name: z
    .string()
    .trim()
    .min(1, { error: () => t('apiKeys:create.nameRequired') })
    .max(100, { error: () => t('apiKeys:create.nameTooLong', { max: 100 }) }),
  expiration: z.enum([
    '3600',
    '86400',
    '604800',
    '2592000',
    '7776000',
    '15552000',
    '31536000',
    'never',
  ]),
})

function CreateKeyForm({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation(['apiKeys', 'common'])
  const create = useAtomValue(createApiKeyAtom)
  const sessions = useAtomValue(apiKeySessionsAtom)
  const [secret, setSecret] = useState<string | null>(null)
  const form = useForm<z.infer<typeof schema>>({
    resolver: zodResolver(schema),
    defaultValues: { name: '', expiration: '7776000', scope: '' },
  })

  if (secret)
    return (
      <>
        <DialogHeader>
          <DialogTitle>{t('secret.title')}</DialogTitle>
          <DialogDescription>{t('secret.description')}</DialogDescription>
        </DialogHeader>
        <div className="flex gap-2">
          <Input
            aria-label={t('secret.label')}
            readOnly
            value={secret}
            onFocus={(event) => event.currentTarget.select()}
            className="font-mono"
          />
          <CopyButton copyValue={secret} />
        </div>
        <DialogFooter>
          <Button onClick={onClose}>{t('secret.close')}</Button>
        </DialogFooter>
      </>
    )

  return (
    <>
      <DialogHeader>
        <DialogTitle>{t('create.title')}</DialogTitle>
        <DialogDescription>{t('create.description')}</DialogDescription>
      </DialogHeader>
      <Form {...form}>
        <form
          className="min-w-0 space-y-6"
          onSubmit={form.handleSubmit(async ({ name, expiration, scope }) => {
            try {
              const result = await create.mutateAsync({
                name,
                metadata:
                  scope === 'global' ? { scope: 'global' } : { scope: 'session', sessionId: scope },
                expiresIn: expiration === 'never' ? null : Number(expiration),
              })
              setSecret(result.key)
            } catch {
              // The atom shows the error and the form keeps its values.
            }
          })}
        >
          <fieldset disabled={create.isPending} className="min-w-0 space-y-5">
            <legend className="sr-only">{t('create.legend')}</legend>
            <FormField
              control={form.control}
              name="name"
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('create.name')}</FormLabel>
                  <FormControl>
                    <Input
                      placeholder={t('create.namePlaceholder')}
                      autoComplete="off"
                      {...field}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name="scope"
              render={({ field }) => (
                <FormItem className="min-w-0">
                  <FormLabel>{t('create.access')}</FormLabel>
                  <Select value={field.value} onValueChange={field.onChange}>
                    <FormControl>
                      <SelectTrigger
                        className="w-full min-w-0 overflow-hidden [&_[data-slot=select-value]]:min-w-0"
                        onBlur={field.onBlur}
                        ref={field.ref}
                      >
                        <SelectValue placeholder={t('create.accessPlaceholder')} />
                      </SelectTrigger>
                    </FormControl>
                    <SelectContent
                      position="popper"
                      className="max-w-[var(--radix-select-trigger-width)]"
                    >
                      <SelectItem value="global">{t('create.accessGlobal')}</SelectItem>
                      {sessions.data?.map((session) => (
                        <SelectItem
                          key={session.id}
                          value={session.id}
                          className="[&>span:last-child]:min-w-0"
                        >
                          <span className="block truncate" title={session.displayName}>
                            {session.displayName}
                          </span>
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  <FormDescription>{t('create.accessHelp')}</FormDescription>
                  {sessions.isPending && (
                    <p role="status" className="text-sm">
                      {t('create.sessionsLoading')}
                    </p>
                  )}
                  {sessions.isError && (
                    <div role="alert" className="text-sm">
                      {t('create.sessionsFailed')}
                      <Button type="button" variant="link" onClick={() => void sessions.refetch()}>
                        {t('common:retry')}
                      </Button>
                    </div>
                  )}
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name="expiration"
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('create.expiration')}</FormLabel>
                  <Select
                    value={field.value}
                    onValueChange={field.onChange}
                    disabled={create.isPending}
                  >
                    <FormControl>
                      <SelectTrigger className="w-full" onBlur={field.onBlur} ref={field.ref}>
                        <SelectValue placeholder={t('create.expirationPlaceholder')} />
                      </SelectTrigger>
                    </FormControl>
                    <SelectContent position="popper">
                      {expirations.map((option) => (
                        <SelectItem key={option.value} value={option.value}>
                          {t(option.label, { count: option.count })}
                        </SelectItem>
                      ))}
                      <SelectItem value="never">{t('noExpiration')}</SelectItem>
                    </SelectContent>
                  </Select>
                  {field.value === 'never' && (
                    <FormDescription>{t('create.neverHelp')}</FormDescription>
                  )}
                  <FormMessage />
                </FormItem>
              )}
            />
          </fieldset>
          <DialogFooter>
            <Button type="button" variant="ghost" disabled={create.isPending} onClick={onClose}>
              {t('common:cancel')}
            </Button>
            <Button type="submit" disabled={create.isPending}>
              {create.isPending ? t('create.busy') : t('create.submit')}
            </Button>
          </DialogFooter>
        </form>
      </Form>
    </>
  )
}

export default function CreateKeyDialog({
  open,
  onOpenChange,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const create = useAtomValue(createApiKeyAtom)
  return (
    <Dialog
      open={open}
      onOpenChange={(value) => {
        if (!create.isPending) {
          if (!value) create.reset()
          onOpenChange(value)
        }
      }}
    >
      <DialogContent className="sm:max-w-md">
        {open && (
          <CreateKeyForm
            onClose={() => {
              create.reset()
              onOpenChange(false)
            }}
          />
        )}
      </DialogContent>
    </Dialog>
  )
}
