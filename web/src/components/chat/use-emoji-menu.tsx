import { atom, useAtomValue } from 'jotai'
import { Smile } from 'lucide-react'
import { type KeyboardEvent, type RefObject, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { emojiIndexAtom } from '@/atoms/emoji'
import { CommandItem } from '@/components/ui/command'
import type { Locale } from '@/i18n/locales'
import { insertEmoji } from '@/lib/chat/emoji'
import { emojiQuery, searchEmojis } from '@/lib/chat/emoji-search'
import ComposerMenu from './composer-menu'
import { useCaretMenu } from './use-caret-menu'

const maxItems = 20
const closedAtom = atom(null)

/** The emoji list that `:` and a name open in a text field. */
export function useEmojiMenu({
  input,
  text,
  maxLength,
  disabled,
  onChange,
  menuClassName,
}: {
  input: RefObject<HTMLTextAreaElement | null>
  text: string
  maxLength: number
  disabled?: boolean
  onChange: (text: string) => void
  menuClassName?: string
}) {
  const { t, i18n } = useTranslation('chat')
  const state = useCaretMenu({ input, trigger: ':', text, enabled: !disabled, find: emojiQuery })
  const { active } = state
  const query = active?.query
  // The names load with the first search, not with the chat.
  const index = useAtomValue(
    query === undefined ? closedAtom : emojiIndexAtom(i18n.language as Locale),
  )
  const data = index?.data
  const items = useMemo(
    () => (data && query !== undefined ? searchEmojis(data, query, maxItems) : []),
    [data, query],
  )
  const loading = !!index?.isFetching && !data
  const error = loading ? null : (index?.error ?? null)
  const open = !!active && (loading || !!error || items.length > 0)
  const selected = items.find((item) => item.id === state.highlighted) ?? items[0]

  /** False when the text has no room for it. */
  function choose(emoji: string): boolean {
    if (!active) return false
    const result = insertEmoji(text, emoji, active.start, active.end, maxLength)
    if (!result) {
      toast.error(t('emoji.tooLong'))
      return false
    }
    state.replace(() => onChange(result.value), result.cursor)
    return true
  }

  return {
    open,
    menu: open && (
      <ComposerMenu
        icon={<Smile aria-hidden="true" className="size-3.5" />}
        title={t('emoji.title')}
        loading={loading && t('emoji.loading')}
        error={error}
        selected={selected?.id ?? ''}
        onHighlight={state.setHighlighted}
        onRetry={() => {
          void index?.refetch()
        }}
        onActiveItemChange={state.onActiveItemChange}
        className={menuClassName}
      >
        {items.map((item) => (
          <CommandItem
            key={item.id}
            value={item.id}
            onMouseDown={(event) => event.preventDefault()}
            onSelect={() => choose(item.emoji)}
            className="cursor-pointer gap-3 rounded-xl px-3 py-2"
          >
            <span aria-hidden="true" className="text-xl leading-none">
              {item.emoji}
            </span>
            <span className="min-w-0 flex-1 truncate">{item.label}</span>
          </CommandItem>
        ))}
      </ComposerMenu>
    ),
    aria: state.aria(open),
    /** True when it put an emoji in the place of the typed text. */
    onType(field: HTMLTextAreaElement, composing: boolean): boolean {
      // The closing colon of `:tada:`. Any other name stays as it was typed.
      const match = [selected, items[0]].find((item) => item?.exact)
      if (
        active &&
        match &&
        // A phone keyboard would write the word that it is composing again, after the emoji.
        !composing &&
        field.selectionStart === active.end + 1 &&
        field.value === `${text.slice(0, active.end)}:${text.slice(active.end)}` &&
        choose(match.emoji)
      )
        return true
      state.onType(field)
      return false
    },
    onSelect: state.onSelect,
    onBlur: state.onBlur,
    /** True when the menu used the key. */
    onKeyDown: (event: KeyboardEvent) =>
      open &&
      // `R$:100` is a text to send. The closing colon, an arrow key or a click still choose the emoji.
      !(event.key === 'Enter' && /^\d+$/.test(query ?? '') && !state.highlighted) &&
      state.onKeyDown(event, {
        ids: items.map((item) => item.id),
        selected: selected?.id,
        loading,
        onEnter: () => {
          if (selected) choose(selected.emoji)
        },
      }),
  }
}
