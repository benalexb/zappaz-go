import { Users } from 'lucide-react'
import { Avatar, AvatarFallback, AvatarImage } from '@/components/ui/avatar'
import { cn } from '@/lib/utils'

export default function ContactAvatar({
  initials,
  avatarUrl,
  group,
  className,
}: {
  initials: string
  avatarUrl?: string | null
  group?: boolean
  className?: string
}) {
  return (
    <Avatar aria-hidden="true" className={cn('size-11', className)}>
      {avatarUrl && <AvatarImage src={avatarUrl} alt="" />}
      <AvatarFallback className="bg-primary/10 font-medium text-foreground">
        {group ? <Users className="size-1/2" /> : initials}
      </AvatarFallback>
    </Avatar>
  )
}
