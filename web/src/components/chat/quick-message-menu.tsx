import { Zap } from 'lucide-react'
import type { ComponentProps } from 'react'
import { useTranslation } from 'react-i18next'
import { CommandEmpty, CommandItem } from '@/components/ui/command'
import type { QuickMessage } from '@/lib/chat/quick-messages'
import ComposerMenu from './composer-menu'

export default function QuickMessageMenu({
  items,
  loading,
  onSelect,
  ...menu
}: {
  items: QuickMessage[]
  loading: boolean
  onSelect: (item: QuickMessage) => void
} & Pick<
  ComponentProps<typeof ComposerMenu>,
  'selected' | 'error' | 'onHighlight' | 'onRetry' | 'onActiveItemChange'
>) {
  const { t } = useTranslation('chat')
  return (
    <ComposerMenu
      {...menu}
      icon={<Zap aria-hidden="true" className="size-3.5" />}
      title={t('quickMessages.title')}
      loading={loading && t('quickMessages.loading')}
    >
      <CommandEmpty>{t('quickMessages.notFound')}</CommandEmpty>
      {items.map((item) => (
        <CommandItem
          key={item.id}
          value={item.id}
          onMouseDown={(event) => event.preventDefault()}
          onSelect={() => onSelect(item)}
          className="cursor-pointer gap-3 rounded-xl px-3 py-3"
        >
          <span className="flex size-8 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
            <Zap aria-hidden="true" className="size-4" />
          </span>
          <div className="min-w-0 flex-1 space-y-1">
            <div className="flex flex-wrap items-center gap-x-2">
              <span className="font-medium text-primary">{`/${item.command}`}</span>
              <span className="truncate font-medium">{item.name}</span>
            </div>
            <p className="line-clamp-2 text-xs text-muted-foreground">{item.message}</p>
          </div>
        </CommandItem>
      ))}
    </ComposerMenu>
  )
}
