import type { ChangeEvent, KeyboardEvent, SyntheticEvent } from 'react'
import { useEmojiMenu } from './use-emoji-menu'
import { useMentionMenu } from './use-mention-menu'

/** The lists that `@` and `:` open in a field where a person writes a message. One is open at a time. */
export function useTextMenus(options: Parameters<typeof useMentionMenu>[0]) {
  const mention = useMentionMenu(options)
  const emoji = useEmojiMenu({
    ...options,
    disabled: options.disabled || (mention.open && !mention.failed),
    onChange: (text) => options.onChange(text, [...options.chosen]),
  })
  return {
    open: mention.open || emoji.open,
    menu: emoji.menu || mention.menu,
    aria: emoji.open ? emoji.aria : mention.aria,
    /** For each change of the field. True when a menu has already changed it to another text. */
    onType({ target, nativeEvent }: ChangeEvent<HTMLTextAreaElement>): boolean {
      mention.onType(target)
      return emoji.onType(target, (nativeEvent as InputEvent).isComposing)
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
    onKeyDown: (event: KeyboardEvent) => emoji.onKeyDown(event) || mention.onKeyDown(event),
  }
}
