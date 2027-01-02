import {
  type KeyboardEvent,
  type RefObject,
  type SyntheticEvent,
  useCallback,
  useState,
} from 'react'
import { flushSync } from 'react-dom'
import { handleMenuKey } from './composer-menu'

/** The state of a menu that a character opens at the caret of a text field, such as `@` or `:`. */
export function useCaretMenu({
  input,
  trigger,
  text,
  enabled,
  find,
}: {
  input: RefObject<HTMLTextAreaElement | null>
  trigger: string
  text: string
  enabled: boolean
  /** The place of the trigger and the search between it and the caret. */
  find: (text: string, caret: number) => { start: number; query: string } | null
}) {
  // Only typing opens the menu, so that a click in the text does not.
  const [caret, setCaret] = useState<number | null>(null)
  const [dismissed, setDismissed] = useState<number | null>(null)
  const [highlighted, setHighlighted] = useState('')
  const [aria, setAria] = useState<{ listId: string; optionId: string | undefined } | null>(null)
  const onActiveItemChange = useCallback((listId: string, optionId: string | undefined) => {
    setAria((previous) =>
      previous?.listId === listId && previous.optionId === optionId
        ? previous
        : { listId, optionId },
    )
  }, [])
  const found = enabled && caret !== null ? find(text, caret) : null
  return {
    /** What the person is searching for, unless they closed the menu. */
    active: found && caret !== null && found.start !== dismissed ? { ...found, end: caret } : null,
    highlighted,
    setHighlighted,
    onActiveItemChange,
    /** Closes the menu, makes the change and puts the caret at `position` of the new text. */
    replace(change: () => void, position: number) {
      // Not in the next frame: a person who types on would already have a letter in the wrong place.
      flushSync(() => {
        setCaret(null)
        change()
      })
      input.current?.focus()
      input.current?.setSelectionRange(position, position)
    },
    dismiss: setDismissed,
    aria: (open: boolean) =>
      ({
        role: 'combobox',
        'aria-expanded': open,
        'aria-controls': open ? aria?.listId : undefined,
        'aria-activedescendant': open ? aria?.optionId : undefined,
        'aria-autocomplete': 'list',
      }) as const,
    /** Call it with the new text of the field. True when a search starts with it. */
    onType(field: HTMLTextAreaElement): boolean {
      const next = find(field.value, field.selectionStart)
      setHighlighted('')
      setCaret(next && field.selectionStart)
      // Another trigger can come to stand where the closed one was: after sending, in the caption of
      // the next file, or when the search is deleted back to it.
      if (
        dismissed !== null &&
        (text[dismissed] !== trigger ||
          field.value[dismissed] !== trigger ||
          field.selectionStart === dismissed + 1)
      )
        setDismissed(null)
      return enabled && !!next && !found
    },
    onSelect(event: SyntheticEvent<HTMLTextAreaElement>) {
      if (event.currentTarget.selectionStart !== caret) setCaret(null)
    },
    onBlur: () => setCaret(null),
    /** For an open menu. True when it used the key. */
    onKeyDown(
      event: KeyboardEvent,
      menu: {
        ids: string[]
        selected: string | undefined
        loading: boolean
        onEnter: () => void
      },
    ): boolean {
      // Without an item to choose, Enter does what it does without the menu.
      if (event.key === 'Enter' && menu.selected === undefined && !menu.loading) return false
      return handleMenuKey(event, {
        ids: menu.ids,
        selected: menu.selected,
        onHighlight: setHighlighted,
        onDismiss: () => setDismissed(found?.start ?? null),
        onEnter: menu.onEnter,
      })
    },
  }
}
