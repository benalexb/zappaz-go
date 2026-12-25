import { useAtom } from 'jotai'
import { Loader2Icon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { deleteManagedUserAtom } from '@/atoms/users'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import type { User } from '@/services/types'

interface DeleteManagedUserDialogProps {
  onOpenChange: (open: boolean) => void
  open: boolean
  user: User | null
}

export default function DeleteManagedUserDialog({
  onOpenChange,
  open,
  user,
}: DeleteManagedUserDialogProps) {
  const { t } = useTranslation(['users', 'common'])
  const [{ mutateAsync, isPending }] = useAtom(deleteManagedUserAtom)

  if (!user) return null

  const handleDelete = async () => {
    try {
      await mutateAsync(user.id)
      onOpenChange(false)
    } catch {
      // The mutation already shows the error to the user.
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('delete.title')}</DialogTitle>
          <DialogDescription>
            {t('delete.confirm', {
              name: `${user.firstName} ${user.lastName}`,
              email: user.email,
            })}
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            onClick={() => onOpenChange(false)}
            disabled={isPending}
          >
            {t('common:cancel')}
          </Button>
          <Button type="button" variant="destructive" onClick={handleDelete} disabled={isPending}>
            {isPending && <Loader2Icon className="mr-2 size-4 animate-spin" />}
            {t('delete.submit')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
