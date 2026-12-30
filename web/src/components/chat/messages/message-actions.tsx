import { useAtomValue, useSetAtom } from 'jotai'
import { ChevronDown, Copy, Pencil, Reply, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { applyChatMessagesAtom } from '@/atoms/chat-cache'
import { deleteChatMessageMutationAtom } from '@/atoms/chat-message-actions'
import { chatEditMessageAtom, chatRepliesAtom } from '@/atoms/ui'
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
import { t as translate } from '@/i18n'
import { mentionText } from '@/lib/chat/mentions'
import { messageText } from '@/lib/chat/message-text'
import type { ChatMessage } from '@/lib/chat/types'
import { useParticipantName } from '../use-participant-name'

export default function MessageActions({
  message,
  copyText = null,
}: {
  message: ChatMessage
  /** What the bubble shows in place of the text of the message. */
  copyText?: string | null
}) {
  const { t } = useTranslation(['chat', 'common'])
  const { t: tMessage } = useTranslation('message')
  const text = copyText ?? messageText(message, tMessage)
  const participantName = useParticipantName()
  const setReplies = useSetAtom(chatRepliesAtom)
  const setEditMessage = useSetAtom(chatEditMessageAtom)
  const applyMessages = useSetAtom(applyChatMessagesAtom)
  const mutation = useAtomValue(deleteChatMessageMutationAtom)
  const [confirm, setConfirm] = useState(false)
  const [deleting, setDeleting] = useState(false)
  async function remove() {
    if (deleting) return
    setDeleting(true)
    try {
      const deleted = await mutation.mutateAsync(message)
      applyMessages([deleted])
      setConfirm(false)
    } catch {
      /* The mutation displays the error and preserves the message. */
    } finally {
      setDeleting(false)
    }
  }
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label={t('actions.title')}
            className="absolute right-1 top-1 z-10 size-7 rounded-full bg-card/95 text-muted-foreground shadow-sm transition-opacity group-hover/message:opacity-100 group-focus-within/message:opacity-100 data-[state=open]:opacity-100 [@media(hover:hover)]:opacity-0"
          >
            <ChevronDown aria-hidden="true" className="size-4" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" aria-label={t('actions.title')}>
          <DropdownMenuItem
            onClick={() =>
              setReplies((previous) => ({
                ...previous,
                [`${message.sessionId}/${message.conversationId}`]: message,
              }))
            }
          >
            <Reply aria-hidden="true" />
            {t('actions.reply')}
          </DropdownMenuItem>
          <DropdownMenuItem
            disabled={!text}
            onClick={async () => {
              try {
                await navigator.clipboard.writeText(
                  mentionText(text ?? '', message.mentions, participantName),
                )
                toast.success(translate('chat:actions.copied'))
              } catch {
                toast.error(translate('chat:actions.copyFailed'))
              }
            }}
          >
            <Copy aria-hidden="true" />
            {t('actions.copy')}
          </DropdownMenuItem>
          {message.fromMe &&
            message.type === 'text' &&
            !message.interactive &&
            !message.deletedAt && (
              <DropdownMenuItem onClick={() => setEditMessage(message)}>
                <Pencil aria-hidden="true" />
                {t('actions.edit')}
              </DropdownMenuItem>
            )}
          {message.fromMe && (
            <DropdownMenuItem variant="destructive" onClick={() => setConfirm(true)}>
              <Trash2 aria-hidden="true" />
              {t('actions.delete')}
            </DropdownMenuItem>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      <Dialog
        open={confirm}
        onOpenChange={(open) => {
          if (!deleting) setConfirm(open)
        }}
      >
        <DialogContent showCloseButton={!deleting}>
          <DialogHeader>
            <DialogTitle>{t('actions.deleteTitle')}</DialogTitle>
            <DialogDescription>{t('actions.deleteDescription')}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" disabled={deleting} onClick={() => setConfirm(false)}>
              {t('common:cancel')}
            </Button>
            <Button
              variant="destructive"
              disabled={deleting}
              onClick={() => {
                void remove()
              }}
            >
              {deleting ? t('actions.deleting') : t('actions.delete')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  )
}
