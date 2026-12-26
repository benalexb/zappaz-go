import { useAtom, useAtomValue, useSetAtom } from 'jotai'
import { Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { chatDeleteMutationAtom, deleteChatConversationsAtom } from '@/atoms/chat-delete'
import { chatDeleteConversationIdsAtom } from '@/atoms/ui'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import type { ChatConversation } from '@/lib/chat/types'

export default function DeleteConversationDialog({
  conversations,
}: {
  conversations: ChatConversation[]
}) {
  const { t } = useTranslation(['chat', 'common'])
  const [targetIds, setTargets] = useAtom(chatDeleteConversationIdsAtom)
  const remove = useSetAtom(deleteChatConversationsAtom)
  const { isPending } = useAtomValue(chatDeleteMutationAtom)
  const multiple = targetIds.length > 1
  return (
    <Dialog
      open={targetIds.length > 0}
      onOpenChange={(open) => {
        if (!open && !isPending) setTargets([])
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>
            {multiple
              ? t('deleteConversation.titleMany', { count: targetIds.length })
              : t('deleteConversation.title')}
          </DialogTitle>
          <DialogDescription>
            {multiple
              ? t('deleteConversation.many', { count: targetIds.length })
              : conversations[0]
                ? t(
                    conversations[0].isGroup
                      ? 'deleteConversation.namedGroup'
                      : 'deleteConversation.named',
                    { name: conversations[0].displayName },
                  )
                : t('deleteConversation.selected')}
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" disabled={isPending} onClick={() => setTargets([])}>
            {t('common:cancel')}
          </Button>
          <Button
            variant="destructive"
            disabled={isPending}
            onClick={() => {
              void remove(targetIds)
            }}
          >
            {isPending && <Loader2 aria-hidden="true" className="size-4 animate-spin" />}
            {isPending
              ? t('deleting')
              : multiple
                ? t('list.selection.delete')
                : t('list.actions.delete')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
