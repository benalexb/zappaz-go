import { zodResolver } from '@hookform/resolvers/zod'
import { useAtom, useAtomValue, useSetAtom } from 'jotai'
import { Plus } from 'lucide-react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import {
  chatLabelMutationAtom,
  chatLabelsAtom,
  chatLabelTargetConversationAtom,
  manageChatLabelAtom,
} from '@/atoms/chat-labels'
import { chatLabelManagerAtom, chatLabelTargetAtom, chatSessionIdAtom } from '@/atoms/ui'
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
  type LabelChangesInput,
  labelChangesFormSchema,
  maxConversationLabels,
} from '@/lib/chat/labels'
import type { ConversationDTO } from '@/lib/chat/schemas'

function EditorForm({ conversation }: { conversation: ConversationDTO }) {
  const errorText = useErrorText()
  const { t } = useTranslation(['chat', 'common', 'errors'])
  const labels = useAtomValue(chatLabelsAtom)
  const pending = useAtomValue(chatLabelMutationAtom).isPending
  const mutate = useSetAtom(manageChatLabelAtom)
  const setManager = useSetAtom(chatLabelManagerAtom)
  const [target, setTarget] = useAtom(chatLabelTargetAtom)
  const sessionId = useAtomValue(chatSessionIdAtom)
  const form = useForm<LabelChangesInput>({
    resolver: zodResolver(labelChangesFormSchema),
    defaultValues: { changes: {} },
  })
  // Only what the user changed, so links made elsewhere survive. A label deleted elsewhere loses
  // its checkbox but stays in the form.
  const changes = Object.fromEntries(
    Object.entries(form.watch('changes')).filter(
      ([id, on]) =>
        labels.data?.some((label) => label.id === id) && on !== conversation.labelIds.includes(id),
    ),
  )
  const isChecked = (id: string) => changes[id] ?? conversation.labelIds.includes(id)
  const tooMany =
    (labels.data ?? []).filter((label) => isChecked(label.id)).length > maxConversationLabels
  return (
    <form
      className="space-y-4"
      onSubmit={form.handleSubmit(async () => {
        const saved = await mutate({ action: 'link', conversationId: conversation.id, changes })
        if (saved && sessionId === conversation.sessionId && target === conversation.id)
          setTarget((current) => (current === conversation.id ? null : current))
      })}
    >
      <div className="max-h-[min(55vh,28rem)] overflow-y-auto">
        <Button
          type="button"
          variant="ghost"
          disabled={pending}
          onClick={() => setManager('create')}
          className="mb-2 h-auto w-full justify-start gap-4 px-3 py-3"
        >
          <span className="flex size-9 shrink-0 items-center justify-center rounded-full bg-foreground text-background">
            <Plus aria-hidden="true" className="size-5" />
          </span>
          {t('labels.create')}
        </Button>
        {labels.error && (
          <div role="alert" className="p-3 text-sm">
            <p>{errorText(labels.error, t('errors:loadFailed'))}</p>
            <Button
              type="button"
              variant="outline"
              onClick={() => {
                void labels.refetch()
              }}
            >
              {t('common:retry')}
            </Button>
          </div>
        )}
        {labels.isPending ? (
          <p role="status" className="p-4 text-sm text-muted-foreground">
            {t('labels.loading')}
          </p>
        ) : !labels.data ? null : !labels.data.length ? (
          <p className="p-4 text-sm text-muted-foreground">{t('labels.firstForConversation')}</p>
        ) : (
          <fieldset disabled={pending} className="space-y-1">
            <legend className="sr-only">{t('labels.available')}</legend>
            {labels.data.map((label) => (
              <label
                key={label.id}
                className="flex cursor-pointer items-center gap-4 rounded-xl px-3 py-4 hover:bg-muted/60"
                title={label.description}
              >
                <span className="flex size-9 shrink-0 items-center justify-center">
                  <span className="size-3 rounded-full" style={{ backgroundColor: label.color }} />
                </span>
                <span className="min-w-0 flex-1 truncate text-sm">{label.name}</span>
                <input
                  type="checkbox"
                  checked={isChecked(label.id)}
                  onChange={(event) =>
                    form.setValue('changes', { ...changes, [label.id]: event.target.checked })
                  }
                  className="size-4 shrink-0 accent-primary"
                />
              </label>
            ))}
          </fieldset>
        )}
      </div>
      {tooMany && (
        <p role="alert" className="text-sm text-destructive">
          {t('labels.limit')}
        </p>
      )}
      <DialogFooter>
        <Button type="button" variant="ghost" disabled={pending} onClick={() => setTarget(null)}>
          {t('common:cancel')}
        </Button>
        <Button type="submit" disabled={pending || tooMany || !Object.keys(changes).length}>
          {pending ? t('saving') : t('labels.confirm')}
        </Button>
      </DialogFooter>
    </form>
  )
}

export default function LabelEditorDialog() {
  const { t } = useTranslation(['chat', 'common'])
  const [target, setTarget] = useAtom(chatLabelTargetAtom)
  const pending = useAtomValue(chatLabelMutationAtom).isPending
  const conversation = useAtomValue(chatLabelTargetConversationAtom)
  return (
    <Dialog
      open={!!target}
      onOpenChange={(open) => {
        if (!open && !pending) setTarget(null)
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t('labels.choose')}</DialogTitle>
          <DialogDescription>
            {conversation?.displayName ?? t('labels.conversationFallback')}
          </DialogDescription>
        </DialogHeader>
        {conversation ? (
          <EditorForm
            key={`${conversation.sessionId}/${conversation.id}`}
            conversation={conversation}
          />
        ) : (
          <p role="alert" className="text-sm text-muted-foreground">
            {t('labels.conversationGone')}
          </p>
        )}
      </DialogContent>
    </Dialog>
  )
}
