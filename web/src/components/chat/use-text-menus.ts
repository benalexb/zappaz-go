import type { KeyboardEvent, SyntheticEvent } from 'react'
import { useEmojiMenu } from './use-emoji-menu'
import { useMentionMenu } from './use-mention-menu'

/** The lists that `@` and `:` open in a field where a person writes a message. One is open at a time. */
export function useTextMenus(options: Parameters<typeof useMentionMenu>[0]) {
  const mention = useMentionMenu(options)
  const emoji = useEmojiMenu({
    ...options,
    disabled: options.disabled || mention.open,
    onChange: (text) => options.onChange(text, [...options.chosen]),
  })
  return {
    open: mention.open || emoji.open,
    menu: mention.menu || emoji.menu,
    aria: emoji.open ? emoji.aria : mention.aria,
    /** Call it with the new text of the field. True when a menu has already changed it to another text. */
    onType(field: HTMLTextAreaElement): boolean {
      mention.onType(field)
      return emoji.onType(field)
    },
    onSelect(event: SyntheticEvent<HTMLTextAreaElement>) {
      mention.onSelect(event)
      emoji.onSelect(event)
    },
    onBlur() {
      mention.onBlur()
      emoji.onBlur()
    },
    /** True when a menu used the key. */
    onKeyDown: (event: KeyboardEvent) => mention.onKeyDown(event) || emoji.onKeyDown(event),
  }
}
