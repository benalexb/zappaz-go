import { zodResolver } from '@hookform/resolvers/zod'
import { useAtom } from 'jotai'
import { Loader2Icon } from 'lucide-react'
import { useEffect } from 'react'
import { Controller, useForm, useWatch } from 'react-hook-form'
import { Trans, useTranslation } from 'react-i18next'
import * as z from 'zod'
import { updateSessionAtom } from '@/atoms/session'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { useServerIssues } from '@/hooks/use-server-issues'
import { t } from '@/i18n'
import type { SessionSchema } from '@/services/types'

const settingsSchema = z
  .object({
    signatureEnabled: z.boolean(),
    signatureName: z
      .string()
      .trim()
      .max(100, { error: () => t('sessions:settings.tooLong', { max: 100 }) })
      .regex(/^[^\r\n]*$/, { error: () => t('sessions:settings.signature.singleLine') }),
    syncFullHistory: z.boolean(),
    ignoreGroups: z.boolean(),
    markOnlineOnConnect: z.boolean(),
    rejectCalls: z.boolean(),
    messageOnCall: z
      .string()
      .max(4096, { error: () => t('sessions:settings.tooLong', { max: 4096 }) }),
  })
  .refine((data) => !data.signatureEnabled || !!data.signatureName, {
    path: ['signatureName'],
    error: () => t('sessions:settings.signature.required'),
  })

type SettingsFormValues = z.infer<typeof settingsSchema>

const connectionSettings = [
  {
    name: 'syncFullHistory',
    label: 'settings.connection.sync',
    description: 'settings.connection.syncDescription',
  },
  {
    name: 'ignoreGroups',
    label: 'settings.connection.groups',
    description: 'settings.connection.groupsDescription',
  },
  {
    name: 'markOnlineOnConnect',
    label: 'settings.connection.online',
    description: 'settings.connection.onlineDescription',
  },
] as const

export default function SessionSettings({ session }: { session: SessionSchema }) {
  const { t } = useTranslation('sessions')
  const [{ isPending: loading, error, mutate: updateSession }] = useAtom(updateSessionAtom)
  const form = useForm<SettingsFormValues>({
    resolver: zodResolver(settingsSchema),
    mode: 'onChange',
    defaultValues: {
      signatureEnabled: session.config.signatureEnabled,
      signatureName: session.config.signatureName,
      syncFullHistory: session.config.syncFullHistory,
      ignoreGroups: session.config.ignoreGroups,
      markOnlineOnConnect: session.config.markOnlineOnConnect,
      rejectCalls: session.config.rejectCalls,
      messageOnCall: session.config.messageOnCall ?? '',
    },
  })
  useServerIssues(form, error)
  const { reset } = form
  const signatureName = useWatch({ control: form.control, name: 'signatureName' })

  useEffect(() => {
    reset(
      {
        signatureEnabled: session.config.signatureEnabled,
        signatureName: session.config.signatureName,
        syncFullHistory: session.config.syncFullHistory,
        ignoreGroups: session.config.ignoreGroups,
        markOnlineOnConnect: session.config.markOnlineOnConnect,
        rejectCalls: session.config.rejectCalls,
        messageOnCall: session.config.messageOnCall ?? '',
      },
      { keepDirtyValues: true },
    )
  }, [reset, session.config])

  function onSubmit(data: SettingsFormValues) {
    updateSession(
      { id: session.id, req: { config: data } },
      {
        onSuccess: () => reset(data),
      },
    )
  }

  return (
    <form onSubmit={form.handleSubmit(onSubmit)} className="space-y-6">
      <header>
        <h2 className="text-lg font-semibold">{t('settings.title')}</h2>
        <p className="mt-1 text-sm text-muted-foreground">{t('settings.description')}</p>
      </header>

      <fieldset disabled={loading} className="min-w-0 space-y-6 disabled:opacity-70">
        <section
          aria-labelledby="signature-heading"
          className="grid gap-4 border-t pt-6 md:grid-cols-[minmax(0,1fr)_minmax(0,2fr)] md:gap-8"
        >
          <div>
            <h3 id="signature-heading" className="text-sm font-medium">
              {t('settings.signature.title')}
            </h3>
            <p className="mt-1 max-w-sm text-sm text-muted-foreground">
              {t('settings.signature.description')}
            </p>
          </div>
          <div className="min-w-0 space-y-4">
            <div className="flex items-center justify-between gap-4">
              <Label htmlFor="signature-enabled">{t('settings.signature.enabled')}</Label>
              <Controller
                control={form.control}
                name="signatureEnabled"
                render={({ field }) => (
                  <Switch
                    id="signature-enabled"
                    name={field.name}
                    ref={field.ref}
                    checked={field.value}
                    onCheckedChange={field.onChange}
                    onBlur={field.onBlur}
                    disabled={loading}
                  />
                )}
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="signature-name">{t('settings.signature.name')}</Label>
              <Controller
                control={form.control}
                name="signatureName"
                render={({ field }) => (
                  <Input
                    {...field}
                    id="signature-name"
                    placeholder={t('settings.signature.placeholder')}
                    maxLength={100}
                    aria-invalid={!!form.formState.errors.signatureName}
                    aria-describedby={
                      form.formState.errors.signatureName
                        ? 'signature-name-error'
                        : 'signature-name-help'
                    }
                  />
                )}
              />
              {form.formState.errors.signatureName ? (
                <p id="signature-name-error" role="alert" className="text-xs text-destructive">
                  {form.formState.errors.signatureName.message}
                </p>
              ) : (
                <p id="signature-name-help" className="text-xs text-muted-foreground">
                  {t('settings.signature.help')}
                </p>
              )}
            </div>
            {signatureName.trim() && (
              <div className="space-y-2 rounded-md bg-muted/50 p-3">
                <p className="text-xs text-muted-foreground">{t('settings.signature.preview')}</p>
                <p className="break-words text-sm">
                  <strong>{`${signatureName.trim()}:`}</strong>
                  <br />
                  {t('settings.signature.previewText')}
                </p>
              </div>
            )}
          </div>
        </section>

        <section
          aria-labelledby="connection-heading"
          className="grid gap-4 border-t pt-6 md:grid-cols-[minmax(0,1fr)_minmax(0,2fr)] md:gap-8"
        >
          <div>
            <h3 id="connection-heading" className="text-sm font-medium">
              {t('settings.connection.title')}
            </h3>
            <p className="mt-1 text-sm text-muted-foreground">
              {t('settings.connection.description')}
            </p>
          </div>
          <div className="min-w-0 space-y-5">
            {connectionSettings.map((setting) => (
              <div key={setting.name} className="flex items-start justify-between gap-4">
                <div className="space-y-1">
                  <Label htmlFor={setting.name}>{t(setting.label)}</Label>
                  <p id={`${setting.name}-description`} className="text-xs text-muted-foreground">
                    {t(setting.description)}
                  </p>
                </div>
                <Controller
                  control={form.control}
                  name={setting.name}
                  render={({ field }) => (
                    <Switch
                      id={setting.name}
                      name={field.name}
                      ref={field.ref}
                      checked={field.value}
                      onCheckedChange={field.onChange}
                      onBlur={field.onBlur}
                      disabled={loading}
                      aria-describedby={`${setting.name}-description`}
                    />
                  )}
                />
              </div>
            ))}
          </div>
        </section>

        <section
          aria-labelledby="calls-heading"
          className="grid gap-4 border-t pt-6 md:grid-cols-[minmax(0,1fr)_minmax(0,2fr)] md:gap-8"
        >
          <div>
            <h3 id="calls-heading" className="text-sm font-medium">
              {t('settings.calls.title')}
            </h3>
            <p className="mt-1 text-sm text-muted-foreground">{t('settings.calls.description')}</p>
          </div>
          <div className="min-w-0 space-y-4">
            <div className="flex items-center justify-between gap-4">
              <Label htmlFor="reject-calls">{t('settings.calls.reject')}</Label>
              <Controller
                control={form.control}
                name="rejectCalls"
                render={({ field }) => (
                  <Switch
                    id="reject-calls"
                    name={field.name}
                    ref={field.ref}
                    checked={field.value}
                    onCheckedChange={field.onChange}
                    onBlur={field.onBlur}
                    disabled={loading}
                  />
                )}
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="messageOnCall">
                <Trans
                  t={t}
                  i18nKey="settings.calls.message"
                  components={{ optional: <span className="font-normal text-muted-foreground" /> }}
                />
              </Label>
              <Controller
                control={form.control}
                name="messageOnCall"
                render={({ field }) => (
                  <Input
                    {...field}
                    id="messageOnCall"
                    placeholder={t('settings.calls.placeholder')}
                    maxLength={4096}
                    aria-describedby="call-message-help"
                  />
                )}
              />
              <p id="call-message-help" className="text-xs text-muted-foreground">
                {t('settings.calls.help')}
              </p>
              {form.formState.errors.messageOnCall && (
                <p role="alert" className="text-xs text-destructive">
                  {form.formState.errors.messageOnCall.message}
                </p>
              )}
            </div>
          </div>
        </section>
      </fieldset>

      <footer className="flex flex-wrap items-center justify-end gap-3 border-t pt-4">
        <p role="status" className="mr-auto text-xs text-muted-foreground">
          {form.formState.isDirty ? t('settings.dirty') : t('settings.clean')}
        </p>
        <Button
          type="button"
          variant="outline"
          disabled={!form.formState.isDirty || loading}
          onClick={() => reset()}
        >
          {t('settings.discard')}
        </Button>
        <Button type="submit" disabled={!form.formState.isDirty || loading}>
          {loading && <Loader2Icon aria-hidden="true" className="motion-safe:animate-spin" />}
          {loading ? t('settings.saving') : t('settings.save')}
        </Button>
      </footer>
    </form>
  )
}
