import { zodResolver } from '@hookform/resolvers/zod'
import { useAtom, useAtomValue, useSetAtom } from 'jotai'
import { Check, Loader2 } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import type { z } from 'zod'
import { applyChatMessagesAtom } from '@/atoms/chat-cache'
import { chatMembersAtom, chatParticipantsAtom } from '@/atoms/chat-members'
import { editChatMessageMutationAtom } from '@/atoms/chat-message-actions'
import { chatEditMessageAtom } from '@/atoms/ui'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Textarea } from '@/components/ui/textarea'
import { useServerIssues } from '@/hooks/use-server-issues'
import {
  decodeMentions,
  encodeMentions,
  jidUser,
  keptMentions,
  mentionCandidates,
} from '@/lib/chat/mentions'
import type { ChatConversation, ChatMessage } from '@/lib/chat/types'
import { editChatMessageSchema } from '@/services/chat'
import { useTextMenus } from '../use-text-menus'
import MessageFormattedText from './message-formatted-text'
import MessageFrame from './message-frame'
import MessageMetadata from './message-metadata'
import MessageReply from './message-reply'

export default function EditMessageDialog({
  conversation,
}: {
  conversation: ChatConversation | undefined
}) {
  const [target, setTarget] = useAtom(chatEditMessageAtom)
  const sessionId = conversation?.sessionId
  const conversationId = conversation?.id
  useEffect(
    () => () => {
      setTarget((selected) =>
        selected?.sessionId === sessionId && selected?.conversationId === conversationId
          ? null
          : selected,
      )
    },
    [sessionId, conversationId, setTarget],
  )
  if (!target || target.sessionId !== sessionId || target.conversationId !== conversationId)
    return null
  const current = conversation?.messages.find((message) => message.id === target.id) ?? target
  return (
    <EditMessageForm
      key={target.id}
      message={current}
      onClose={() => setTarget((selected) => (selected?.id === target.id ? null : selected))}
    />
  )
}

function EditMessageForm({ message, onClose }: { message: ChatMessage; onClose: () => void }) {
  const { t } = useTranslation('chat')
  const original = useRef(message).current
  const members = useAtomValue(chatMembersAtom).data
  const people = useAtomValue(chatParticipantsAtom)
  // The field shows names. WhatsApp's text has the numbers of the mentioned members.
  const [initial] = useState(() => {
    const labels = new Map(
      mentionCandidates(members ?? [], people).map(({ jid, label }) => [jidUser(jid), label]),
    )
    return decodeMentions(original.text ?? '', original.mentions, (user) => labels.get(user))
  })
  const [chosen, setChosen] = useState(initial.mentions)
  const input = useRef<HTMLTextAreaElement | null>(null)
  const mutation = useAtomValue(editChatMessageMutationAtom)
  const applyMessages = useSetAtom(applyChatMessagesAtom)
  const form = useForm<z.infer<typeof editChatMessageSchema>>({
    resolver: zodResolver(editChatMessageSchema),
    defaultValues: { text: initial.text },
    mode: 'onChange',
  })
  useServerIssues(form, mutation.error)
  const submitting = form.formState.isSubmitting
  const text = form.watch('text')
  const unavailable = !!message.deletedAt
  const menus = useTextMenus({
    input,
    text,
    chosen,
    maxLength: 65536,
    disabled: submitting || unavailable,
    onChange: (value, mentions) => {
      setChosen(mentions)
      form.setValue('text', value, { shouldValidate: true })
    },
    // The dialog cuts off what goes past its edge, and the selected item is at the top.
    menuClassName: 'inset-x-0 md:inset-x-0 [&_[cmdk-list]]:max-h-44',
  })
  const field = form.register('text')
  async function save(body: z.infer<typeof editChatMessageSchema>) {
    if (submitting || unavailable || body.text === initial.text) return
    const edited = encodeMentions(body.text, chosen)
    // The field has no name for a member who left the group, or for a mention without a number.
    const kept = keptMentions(original.mentions, original.text ?? '', edited.text)
    try {
      const updated = await mutation.mutateAsync({
        ...original,
        text: edited.text,
        mentions: [...new Set([...edited.mentions, ...kept])],
      })
      applyMessages([updated])
      onClose()
    } catch {
      // The mutation reports the error; keep the draft available for correction.
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !submitting) onClose()
      }}
    >
      <DialogContent
        className="gap-0 overflow-hidden p-0 sm:max-w-2xl"
        showCloseButton={!submitting}
        onEscapeKeyDown={(event) => {
          if (menus.open) event.preventDefault()
        }}
        onOpenAutoFocus={(event) => {
          event.preventDefault()
          form.setFocus('text')
        }}
      >
        <DialogHeader className="px-6 py-5 text-left">
          <DialogTitle>{t('edit.title')}</DialogTitle>
          <DialogDescription className="sr-only">{t('edit.description')}</DialogDescription>
        </DialogHeader>
        <section
          className="flex min-h-48 items-center bg-muted/30 px-6 py-8 sm:min-h-64"
          aria-label={t('edit.preview')}
        >
          <ul className="max-h-64 w-full overflow-y-auto">
            <MessageFrame id={`edit-preview-${original.id}`} fromMe>
              <MessageReply reply={original.replyTo} />
              <p className="whitespace-pre-wrap text-sm leading-relaxed [overflow-wrap:anywhere]">
                <MessageFormattedText text={original.text ?? ''} mentions={original.mentions} />
              </p>
              <MessageMetadata message={original} />
            </MessageFrame>
          </ul>
        </section>
        <form onSubmit={form.handleSubmit(save)} className="space-y-2 p-5">
          <div className="flex items-end gap-3">
            <div className="relative min-w-0 flex-1">
              {menus.menu}
              <label htmlFor={`edit-text-${original.id}`} className="sr-only">
                {t('edit.text')}
              </label>
              <Textarea
                {...field}
                {...menus.aria}
                ref={(element) => {
                  field.ref(element)
                  input.current = element
                }}
                onChange={(event) => {
                  if (!menus.onType(event)) void field.onChange(event)
                }}
                onSelect={menus.onSelect}
                onBlur={(event) => {
                  menus.onBlur()
                  void field.onBlur(event)
                }}
                id={`edit-text-${original.id}`}
                rows={2}
                maxLength={65536}
                disabled={submitting || unavailable}
                aria-invalid={!!form.formState.errors.text}
                aria-describedby={
                  form.formState.errors.text ? `edit-error-${original.id}` : undefined
                }
                className="max-h-40 min-h-20 resize-none border-0 border-b-2 rounded-none bg-transparent px-1 shadow-none focus-visible:ring-0"
                onKeyDown={(event) => {
                  if (!event.nativeEvent.isComposing && menus.onKeyDown(event)) return
                  if (event.key === 'Enter' && !event.shiftKey && !event.nativeEvent.isComposing) {
                    event.preventDefault()
                    // A key that is held down after choosing from a list must not save.
                    if (!event.repeat) void form.handleSubmit(save)()
                  }
                }}
              />
            </div>
            <Button
              type="submit"
              size="icon"
              className="mb-2 size-12 shrink-0 rounded-full"
              disabled={
                submitting || unavailable || !form.formState.isValid || text === initial.text
              }
              aria-label={submitting ? t('edit.saving') : t('edit.save')}
            >
              {submitting ? (
                <Loader2 className="size-5 animate-spin" aria-hidden="true" />
              ) : (
                <Check className="size-6" aria-hidden="true" />
              )}
            </Button>
          </div>
          {form.formState.errors.text && (
            <p id={`edit-error-${original.id}`} role="alert" className="text-sm text-destructive">
              {form.formState.errors.text.message}
            </p>
          )}
          {unavailable && (
            <p role="alert" className="text-sm text-destructive">
              {t('edit.unavailable')}
            </p>
          )}
          {submitting && (
            <p role="status" className="sr-only">
              {t('edit.savingStatus')}
            </p>
          )}
        </form>
      </DialogContent>
    </Dialog>
  )
}
