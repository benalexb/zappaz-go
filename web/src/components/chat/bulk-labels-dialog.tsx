import { zodResolver } from '@hookform/resolvers/zod'
import { useAtom, useAtomValue, useSetAtom } from 'jotai'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import {
  applyChatBulkLabelsAtom,
  chatBulkLabelConversationsAtom,
  chatBulkLabelsMutationAtom,
  chatLabelsAtom,
} from '@/atoms/chat-labels'
import {
  chatBulkLabelsOpenAtom,
  chatConversationSelectionAtom,
  chatSessionIdAtom,
} from '@/atoms/ui'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { useErrorText } from '@/hooks/use-error-text'
import {
  type ChatLabel,
  getBulkLabelState,
  type LabelChangesInput,
  labelChangesFormSchema,
} from '@/lib/chat/labels'
import type { ConversationDTO } from '@/lib/chat/schemas'

function BulkLabelsForm({
  conversations,
  labels,
}: {
  conversations: ConversationDTO[]
  labels: ChatLabel[]
}) {
  const { t } = useTranslation(['chat', 'common'])
  const apply = useSetAtom(applyChatBulkLabelsAtom)
  const setOpen = useSetAtom(chatBulkLabelsOpenAtom)
  const pending = useAtomValue(chatBulkLabelsMutationAtom).isPending
  const form = useForm<LabelChangesInput>({
    resolver: zodResolver(labelChangesFormSchema),
    defaultValues: { changes: {} },
  })
  // A label deleted elsewhere loses its checkbox but stays in the form.
  const changes = Object.fromEntries(
    Object.entries(form.watch('changes')).filter(([id]) => labels.some((label) => label.id === id)),
  )
  return (
    <form
      className="space-y-4"
      onSubmit={form.handleSubmit(async () => {
        await apply({ changes })
      })}
    >
      {!labels.length ? (
        <p className="text-sm text-muted-foreground">{t('labels.bulk.empty')}</p>
      ) : (
        <fieldset disabled={pending} className="max-h-[min(55vh,28rem)] space-y-1 overflow-y-auto">
          <legend className="sr-only">{t('labels.available')}</legend>
          {labels.map((label) => {
            const initial = getBulkLabelState(conversations, label.id)
            const state = Object.hasOwn(changes, label.id) ? changes[label.id] : initial
            return (
              <label
                key={label.id}
                className="flex cursor-pointer items-center gap-4 px-3 py-4 hover:bg-muted/60"
                title={label.description}
              >
                <span className="flex size-9 shrink-0 items-center justify-center">
                  <span className="size-3 rounded-full" style={{ backgroundColor: label.color }} />
                </span>
                <span className="min-w-0 flex-1 truncate text-sm">{label.name}</span>
                <input
                  type="checkbox"
                  checked={state === true}
                  aria-checked={state === 'indeterminate' ? 'mixed' : state}
                  ref={(input) => {
                    if (input) input.indeterminate = state === 'indeterminate'
                  }}
                  onChange={(event) => {
                    const next = { ...changes }
                    if (event.target.checked === initial) delete next[label.id]
                    else next[label.id] = event.target.checked
                    form.setValue('changes', next, { shouldDirty: true, shouldValidate: true })
                  }}
                  className="size-4 shrink-0 accent-primary"
                />
              </label>
            )
          })}
        </fieldset>
      )}
      {form.formState.errors.changes && (
        <p role="alert" className="text-sm text-destructive">
          {t('labels.bulk.invalid')}
        </p>
      )}
      <DialogFooter>
        <Button type="button" variant="ghost" disabled={pending} onClick={() => setOpen(false)}>
          {t('common:cancel')}
        </Button>
        <Button type="submit" disabled={pending || !Object.keys(changes).length}>
          {pending ? t('saving') : t('labels.confirm')}
        </Button>
      </DialogFooter>
    </form>
  )
}

function BulkLabelsContent() {
  const errorText = useErrorText()
  const { t } = useTranslation(['chat', 'common', 'errors'])
  const labels = useAtomValue(chatLabelsAtom)
  const conversations = useAtomValue(chatBulkLabelConversationsAtom)
  const sessionId = useAtomValue(chatSessionIdAtom)
  const selection = useAtomValue(chatConversationSelectionAtom)
  if (labels.isPending || conversations.isPending || conversations.isFetching)
    return <p role="status">{t('labels.bulk.loading')}</p>
  const error = labels.error ?? conversations.error
  // A failed refresh keeps the form, so the choices that are not saved yet survive it.
  return (
    <>
      {error && (
        <div role="alert" className="space-y-3">
          <p>{errorText(error, t('errors:loadFailed'))}</p>
          <Button
            variant="outline"
            onClick={() => {
              if (labels.error) void labels.refetch()
              if (conversations.error) void conversations.refetch()
            }}
          >
            {t('common:retry')}
          </Button>
        </div>
      )}
      {labels.data && conversations.isSuccess && (
        <BulkLabelsForm
          key={`${sessionId}/${selection?.ids.join(',')}`}
          conversations={conversations.data}
          labels={labels.data}
        />
      )}
    </>
  )
}

export default function BulkLabelsDialog() {
  const { t } = useTranslation(['chat', 'common'])
  const [open, setOpen] = useAtom(chatBulkLabelsOpenAtom)
  const sessionId = useAtomValue(chatSessionIdAtom)
  const selection = useAtomValue(chatConversationSelectionAtom)
  const pending = useAtomValue(chatBulkLabelsMutationAtom).isPending
  return (
    <Dialog
      open={open && !!sessionId && selection?.sessionId === sessionId && !!selection.ids.length}
      onOpenChange={(value) => {
        if (!pending) setOpen(value)
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t('labels.choose')}</DialogTitle>
          <DialogDescription>
            {t('labels.bulk.description', { count: selection?.ids.length ?? 0 })}
          </DialogDescription>
        </DialogHeader>
        {open && <BulkLabelsContent />}
      </DialogContent>
    </Dialog>
  )
}
