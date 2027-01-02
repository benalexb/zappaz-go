import { useAtomValue } from 'jotai'
import { AtSign } from 'lucide-react'
import { type KeyboardEvent, type RefObject, useMemo } from 'react'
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
import ComposerMenu from './composer-menu'
import ContactAvatar from './contact-avatar'
import { useCaretMenu } from './use-caret-menu'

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
  const state = useCaretMenu({
    input,
    trigger: '@',
    text,
    enabled: !!group && !disabled,
    find: mentionQuery,
  })
  const { active } = state
  const candidates = useMemo(
    () =>
      mentionCandidates(members.data ?? [], people).toSorted((a, b) =>
        format.compare(a.label, b.label),
      ),
    [members.data, people, format],
  )
  const items = active ? filterMentions(candidates, active.query).slice(0, maxItems) : []
  const loading = members.isFetching && !members.data
  const error = members.data ? null : members.error
  const open = !!active && (loading || !!error || items.length > 0)
  const selected = items.find((item) => item.jid === state.highlighted) ?? items[0]

  function choose(item: MentionCandidate) {
    if (!active) return
    const before = `${text.slice(0, active.start)}@${item.label} `
    const value = before + text.slice(active.end).replace(/^ /, '')
    if (value.length > maxLength) {
      toast.error(t('mentions.tooLong'))
      return
    }
    state.dismiss(active.start)
    state.replace(
      () =>
        onChange(value, [
          ...chosen.filter(({ label }) => label !== item.label),
          { jid: item.jid, label: item.label },
        ]),
      before.length,
    )
  }

  return {
    open,
    /** True when the open menu has an error and no members. */
    failed: open && !!error,
    menu: open && (
      <ComposerMenu
        icon={<AtSign aria-hidden="true" className="size-3.5" />}
        title={t('mentions.title')}
        loading={loading && t('mentions.loading')}
        error={error}
        selected={selected?.jid ?? ''}
        onHighlight={state.setHighlighted}
        onRetry={() => {
          void members.refetch()
        }}
        onActiveItemChange={state.onActiveItemChange}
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
    aria: state.aria(open),
    /** Call it with the new text of the field. */
    onType(field: HTMLTextAreaElement) {
      if (state.onType(field) && Date.now() - members.dataUpdatedAt > maxAge && !members.isFetching)
        void members.refetch()
    },
    onSelect: state.onSelect,
    onBlur: state.onBlur,
    /** True when the menu used the key. */
    onKeyDown: (event: KeyboardEvent) =>
      open &&
      state.onKeyDown(event, {
        ids: items.map((item) => item.jid),
        selected: selected?.jid,
        loading,
        onEnter: () => {
          if (selected) choose(selected)
        },
      }),
  }
}
