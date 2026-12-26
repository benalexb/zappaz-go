import { useAtomValue } from 'jotai'
import { AtSign } from 'lucide-react'
import {
  type KeyboardEvent,
  type RefObject,
  type SyntheticEvent,
  useCallback,
  useMemo,
  useState,
} from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { selectedChatIsGroupAtom } from '@/atoms/chat-cache'
import { chatMembersAtom, chatParticipantsAtom } from '@/atoms/chat-members'
import { CommandItem } from '@/components/ui/command'
import { useFormat } from '@/hooks/use-format'
import {
  filterMentions,
  type Mention,
  type MentionCandidate,
  mentionCandidates,
  mentionQuery,
} from '@/lib/chat/mentions'
import { contactInitials } from '@/lib/chat/types'
import ComposerMenu, { handleMenuKey } from './composer-menu'
import ContactAvatar from './contact-avatar'

// A group can have 1,024 members. Typing brings the others.
const maxItems = 50
const maxAge = 60_000

/**
 * The member list that `@` opens in a text field of a group conversation. The field shows `@name`;
 * `encodeMentions` makes the text to send from it and from the chosen members.
 */
export function useMentionMenu({
  input,
  text,
  chosen,
  maxLength,
  disabled,
  onChange,
  menuClassName,
}: {
  input: RefObject<HTMLTextAreaElement | null>
  text: string
  chosen: readonly Mention[]
  maxLength: number
  disabled?: boolean
  onChange: (text: string, chosen: Mention[]) => void
  menuClassName?: string
}) {
  const { t } = useTranslation('chat')
  const format = useFormat()
  const group = useAtomValue(selectedChatIsGroupAtom)
  const members = useAtomValue(chatMembersAtom)
  const people = useAtomValue(chatParticipantsAtom)
  // Only typing opens the menu, so that a click in the text does not.
  const [caret, setCaret] = useState<number | null>(null)
  const [dismissed, setDismissed] = useState<number | null>(null)
  const [highlighted, setHighlighted] = useState('')
  const [aria, setAria] = useState<{ listId: string; optionId: string | undefined } | null>(null)
  const updateAria = useCallback((listId: string, optionId: string | undefined) => {
    setAria((previous) =>
      previous?.listId === listId && previous.optionId === optionId
        ? previous
        : { listId, optionId },
    )
  }, [])
  const candidates = useMemo(
    () =>
      mentionCandidates(members.data ?? [], people).toSorted((a, b) =>
        format.compare(a.label, b.label),
      ),
    [members.data, people, format],
  )
  const active = group && !disabled && caret !== null ? mentionQuery(text, caret) : null
  const items = active ? filterMentions(candidates, active.query).slice(0, maxItems) : []
  const loading = members.isFetching && !members.data
  const error = members.data ? null : members.error
  const open = !!active && active.start !== dismissed && (loading || !!error || items.length > 0)
  const selected = items.find((item) => item.jid === highlighted) ?? items[0]

  function choose(item: MentionCandidate) {
    if (!active || caret === null) return
    const before = `${text.slice(0, active.start)}@${item.label} `
    const value = before + text.slice(caret).replace(/^ /, '')
    if (value.length > maxLength) {
      toast.error(t('mentions.tooLong'))
      return
    }
    setDismissed(active.start)
    setCaret(null)
    onChange(value, [
      ...chosen.filter(({ label }) => label !== item.label),
      { jid: item.jid, label: item.label },
    ])
    requestAnimationFrame(() => {
      input.current?.focus()
      input.current?.setSelectionRange(before.length, before.length)
    })
  }

  return {
    open,
    menu: open && (
      <ComposerMenu
        icon={<AtSign aria-hidden="true" className="size-3.5" />}
        title={t('mentions.title')}
        loading={loading && t('mentions.loading')}
        error={error}
        selected={selected?.jid ?? ''}
        onHighlight={setHighlighted}
        onRetry={() => {
          void members.refetch()
        }}
        onActiveItemChange={updateAria}
        className={menuClassName}
      >
        {items.map((item) => (
          <CommandItem
            key={item.jid}
            value={item.jid}
            onMouseDown={(event) => event.preventDefault()}
            onSelect={() => choose(item)}
            className="cursor-pointer gap-3 rounded-xl px-3 py-2"
          >
            <ContactAvatar initials={contactInitials(item.name)} className="size-8 text-xs" />
            <span className="min-w-0 flex-1 truncate font-medium">{item.label}</span>
            {item.phoneNumber && !item.label.includes(item.phoneNumber) && (
              <span className="shrink-0 text-xs text-muted-foreground">{`+${item.phoneNumber}`}</span>
            )}
          </CommandItem>
        ))}
      </ComposerMenu>
    ),
    aria: {
      role: 'combobox',
      'aria-expanded': open,
      'aria-controls': open ? aria?.listId : undefined,
      'aria-activedescendant': open ? aria?.optionId : undefined,
      'aria-autocomplete': 'list',
    } as const,
    /** Call it with the new text of the field. */
    onType(field: HTMLTextAreaElement) {
      const next = group ? mentionQuery(field.value, field.selectionStart) : null
      setHighlighted('')
      setCaret(next && field.selectionStart)
      // Another `@` can come to stand where the closed one was: after sending, in the caption of the
      // next file, or when the name is deleted back to it.
      if (
        dismissed !== null &&
        (text[dismissed] !== '@' ||
          field.value[dismissed] !== '@' ||
          field.selectionStart === dismissed + 1)
      )
        setDismissed(null)
      if (next && !active && Date.now() - members.dataUpdatedAt > maxAge && !members.isFetching)
        void members.refetch()
    },
    onSelect(event: SyntheticEvent<HTMLTextAreaElement>) {
      if (event.currentTarget.selectionStart !== caret) setCaret(null)
    },
    onBlur: () => setCaret(null),
    /** True when the menu used the key. */
    onKeyDown(event: KeyboardEvent): boolean {
      if (!open || !active) return false
      // Without a member to choose, Enter does what it does without the menu.
      if (event.key === 'Enter' && !selected && !loading) return false
      return handleMenuKey(event, {
        ids: items.map((item) => item.jid),
        selected: selected?.jid,
        onHighlight: setHighlighted,
        onDismiss: () => setDismissed(active.start),
        onEnter: () => {
          if (selected) choose(selected)
        },
      })
    },
  }
}
