import { type KeyboardEvent, type ReactNode, useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Command, CommandList } from '@/components/ui/command'
import { useErrorText } from '@/hooks/use-error-text'
import { cn } from '@/lib/utils'

/** Arrows, Enter and Escape of a menu whose focus stays in the text. True when it used the key. */
export function handleMenuKey(
  event: KeyboardEvent,
  menu: {
    ids: string[]
    selected: string | undefined
    onHighlight: (id: string) => void
    onDismiss: () => void
    onEnter: () => void
  },
): boolean {
  if (event.key === 'Escape') menu.onDismiss()
  else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
    const { ids } = menu
    const index = ids.indexOf(menu.selected ?? '')
    const next = ids[(index + (event.key === 'ArrowDown' ? 1 : -1) + ids.length) % ids.length]
    if (next) menu.onHighlight(next)
  } else if (event.key === 'Enter' && !event.shiftKey) menu.onEnter()
  else return false
  event.preventDefault()
  return true
}

/** The list above a text field, with items for `/`, `@` and `:`. The field keeps the focus. */
export default function ComposerMenu({
  icon,
  title,
  loading,
  error,
  selected,
  onHighlight,
  onRetry,
  onActiveItemChange,
  className,
  children,
}: {
  icon: ReactNode
  title: string
  /** The text to show while the items load. */
  loading: string | false
  error: Error | null
  selected: string
  onHighlight: (id: string) => void
  onRetry: () => void
  onActiveItemChange: (listId: string, optionId: string | undefined) => void
  className?: string
  children: ReactNode
}) {
  const errorText = useErrorText()
  const { t } = useTranslation(['chat', 'common', 'errors'])
  const root = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const item = root.current?.querySelector(`[data-value="${CSS.escape(selected)}"]`)
    item?.scrollIntoView({ block: 'nearest' })
    const list = root.current?.querySelector('[cmdk-list]')
    if (list) onActiveItemChange(list.id, item?.id)
  }, [selected, onActiveItemChange])
  return (
    <div
      className={cn(
        'absolute inset-x-3 bottom-full z-20 mb-2 overflow-hidden rounded-2xl border bg-popover shadow-lg md:inset-x-4',
        className,
      )}
    >
      <div className="flex items-center justify-between gap-3 border-b px-4 py-2.5 text-xs text-muted-foreground">
        <span className="flex items-center gap-2 font-medium">
          {icon}
          {title}
        </span>
        <span>{t('menuKeys')}</span>
      </div>
      <Command
        ref={root}
        shouldFilter={false}
        value={selected}
        onValueChange={onHighlight}
        className="rounded-none"
      >
        <CommandList aria-label={title} className="max-h-[min(40dvh,20rem)] p-1.5">
          {loading ? (
            <p role="status" className="p-4 text-sm text-muted-foreground">
              {loading}
            </p>
          ) : error ? (
            <div role="alert" className="space-y-2 p-4 text-sm">
              <p className="text-destructive">{errorText(error, t('errors:loadFailed'))}</p>
              <Button
                type="button"
                variant="outline"
                onMouseDown={(event) => event.preventDefault()}
                onClick={onRetry}
              >
                {t('common:retry')}
              </Button>
            </div>
          ) : (
            children
          )}
        </CommandList>
      </Command>
    </div>
  )
}
