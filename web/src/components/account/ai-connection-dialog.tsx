import { zodResolver } from '@hookform/resolvers/zod'
import { useAtomValue } from 'jotai'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import type { z } from 'zod'
import { createAiConnectionAtom, updateAiConnectionAtom } from '@/atoms/ai-connections'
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
import { useServerIssues } from '@/hooks/use-server-issues'
import {
  type AiConnection,
  aiProviderName,
  aiProviders,
  defaultAiModels,
  defaultTranscriptionModels,
} from '@/lib/ai-connections'
import { aiConnectionFormSchema } from './form-schemas'

type AiConnectionValues = z.infer<ReturnType<typeof aiConnectionFormSchema>>

function AiConnectionForm({
  connection,
  onClose,
}: {
  connection: AiConnection | null
  onClose: () => void
}) {
  const { t } = useTranslation(['account', 'common'])
  const create = useAtomValue(createAiConnectionAtom)
  const update = useAtomValue(updateAiConnectionAtom)
  const isPending = create.isPending || update.isPending
  const form = useForm<AiConnectionValues>({
    resolver: zodResolver(aiConnectionFormSchema(!connection || connection.needsKey)),
    defaultValues: {
      provider: connection?.provider ?? 'openrouter',
      baseUrl: connection?.baseUrl ?? '',
      apiKey: '',
      model: connection?.model ?? defaultAiModels.openrouter,
      transcriptionModel: connection
        ? (connection.transcriptionModel ?? '')
        : defaultTranscriptionModels.openrouter,
    },
  })
  useServerIssues(form, connection ? update.error : create.error)
  const provider = useWatch({ control: form.control, name: 'provider' })

  async function onSubmit({ provider, baseUrl, apiKey, model, ...values }: AiConnectionValues) {
    const transcriptionModel = values.transcriptionModel || null
    try {
      if (!connection)
        await create.mutateAsync({
          provider,
          apiKey,
          model,
          transcriptionModel,
          baseUrl: provider === 'compatible' ? baseUrl : undefined,
        })
      else if (
        apiKey ||
        model !== connection.model ||
        transcriptionModel !== connection.transcriptionModel
      )
        await update.mutateAsync({
          id: connection.id,
          changes: {
            apiKey: apiKey || undefined,
            model: model === connection.model ? undefined : model,
            transcriptionModel:
              transcriptionModel === connection.transcriptionModel ? undefined : transcriptionModel,
          },
        })
      onClose()
    } catch {
      // The atom shows the error and the form keeps its values.
    }
  }

  return (
    <>
      <DialogHeader>
        <DialogTitle>
          {connection
            ? t('ai.editTitle', { provider: aiProviderName(connection) })
            : t('ai.addTitle')}
        </DialogTitle>
        <DialogDescription>
          {connection ? t('ai.editDescription') : t('ai.addDescription')}
        </DialogDescription>
      </DialogHeader>
      <Form {...form}>
        <form className="min-w-0 space-y-6" onSubmit={form.handleSubmit(onSubmit)}>
          <fieldset disabled={isPending} className="min-w-0 space-y-5">
            <legend className="sr-only">{t('ai.title')}</legend>
            {!connection && (
              <FormField
                control={form.control}
                name="provider"
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('ai.provider')}</FormLabel>
                    <Select
                      value={field.value}
                      disabled={isPending}
                      onValueChange={(value: AiConnectionValues['provider']) => {
                        field.onChange(value)
                        // Each provider has its own names for the models.
                        form.setValue('model', defaultAiModels[value])
                        form.setValue('transcriptionModel', defaultTranscriptionModels[value])
                        form.clearErrors()
                      }}
                    >
                      <FormControl>
                        <SelectTrigger className="w-full" onBlur={field.onBlur} ref={field.ref}>
                          <SelectValue />
                        </SelectTrigger>
                      </FormControl>
                      <SelectContent position="popper">
                        {aiProviders.map((name) => (
                          <SelectItem key={name} value={name}>
                            {t(`ai.providers.${name}`)}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}
            {!connection && provider === 'compatible' && (
              <FormField
                control={form.control}
                name="baseUrl"
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('ai.address')}</FormLabel>
                    <FormControl>
                      <Input
                        inputMode="url"
                        placeholder={t('ai.addressPlaceholder')}
                        autoComplete="off"
                        autoCapitalize="none"
                        spellCheck={false}
                        {...field}
                      />
                    </FormControl>
                    <FormDescription>{t('ai.addressHelp')}</FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}
            <FormField
              control={form.control}
              name="apiKey"
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{connection ? t('ai.newKey') : t('ai.key')}</FormLabel>
                  <FormControl>
                    {/* A password field would make the browser offer to save the key as the password of Zappaz. */}
                    <Input
                      className="[-webkit-text-security:disc] placeholder:[-webkit-text-security:none]"
                      placeholder={
                        connection && !connection.needsKey ? t('ai.newKeyPlaceholder') : undefined
                      }
                      autoComplete="off"
                      autoCapitalize="none"
                      autoCorrect="off"
                      spellCheck={false}
                      data-1p-ignore
                      data-bwignore
                      data-lpignore="true"
                      {...field}
                    />
                  </FormControl>
                  <FormDescription>{t('ai.notice')}</FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name="model"
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('ai.model')}</FormLabel>
                  <FormControl>
                    <Input
                      autoComplete="off"
                      autoCapitalize="none"
                      autoCorrect="off"
                      spellCheck={false}
                      {...field}
                    />
                  </FormControl>
                  <FormDescription>{t('ai.modelHelp')}</FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            {provider !== 'anthropic' && (
              <FormField
                control={form.control}
                name="transcriptionModel"
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('ai.transcriptionModel')}</FormLabel>
                    <FormControl>
                      <Input
                        autoComplete="off"
                        autoCapitalize="none"
                        autoCorrect="off"
                        spellCheck={false}
                        {...field}
                      />
                    </FormControl>
                    <FormDescription>{t('ai.transcriptionModelHelp')}</FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}
          </fieldset>
          <DialogFooter>
            <Button type="button" variant="ghost" disabled={isPending} onClick={onClose}>
              {t('common:cancel')}
            </Button>
            <Button type="submit" disabled={isPending}>
              {connection
                ? isPending
                  ? t('ai.saving')
                  : t('ai.save')
                : isPending
                  ? t('ai.adding')
                  : t('ai.submit')}
            </Button>
          </DialogFooter>
        </form>
      </Form>
    </>
  )
}

/** Adds a connection when `target` is `new`, and edits it when `target` is one. */
export default function AiConnectionDialog({
  target,
  onClose,
  onCloseAutoFocus,
}: {
  target: AiConnection | 'new' | null
  onClose: () => void
  onCloseAutoFocus: (event: Event) => void
}) {
  const create = useAtomValue(createAiConnectionAtom)
  const update = useAtomValue(updateAiConnectionAtom)
  // Forgets the key, which the mutation keeps in its variables.
  const close = () => {
    create.reset()
    update.reset()
    onClose()
  }
  return (
    <Dialog
      open={!!target}
      onOpenChange={(open) => {
        if (!open && !create.isPending && !update.isPending) close()
      }}
    >
      <DialogContent className="sm:max-w-md" onCloseAutoFocus={onCloseAutoFocus}>
        {target && (
          <AiConnectionForm connection={target === 'new' ? null : target} onClose={close} />
        )}
      </DialogContent>
    </Dialog>
  )
}
