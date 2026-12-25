import { useAtom, useAtomValue, useSetAtom } from 'jotai'
import { Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { chatContactMutationAtom, removeChatContactAtom } from '@/atoms/chat-contacts'
import { chatDeleteContactAtom } from '@/atoms/ui'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

export default function DeleteContactDialog() {
  const { t } = useTranslation(['chat', 'common'])
  const [target, setTarget] = useAtom(chatDeleteContactAtom)
  const remove = useSetAtom(removeChatContactAtom)
  const { isPending } = useAtomValue(chatContactMutationAtom)
  return (
    <Dialog
      open={!!target}
      onOpenChange={(open) => {
        if (!open && !isPending) setTarget(null)
      }}
    >
      <DialogContent showCloseButton={!isPending}>
        <DialogHeader>
          <DialogTitle>{t('contacts.deleteTitle')}</DialogTitle>
          <DialogDescription>
            {t('contacts.deleteDescription', { name: target?.displayName })}
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" disabled={isPending} onClick={() => setTarget(null)}>
            {t('common:cancel')}
          </Button>
          <Button
            variant="destructive"
            disabled={isPending}
            onClick={() => {
              void remove()
            }}
          >
            {isPending && <Loader2 aria-hidden="true" className="animate-spin" />}
            {isPending ? t('deleting') : t('contacts.delete')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
