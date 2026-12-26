import { useAtomValue } from 'jotai'
import { useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import { selectedChatIsGroupAtom } from '@/atoms/chat-cache'
import { chatParticipantsAtom } from '@/atoms/chat-members'
import { isPerson, jidLabel, jidUser } from '@/lib/chat/mentions'
import type { MessageDTO } from '@/lib/chat/schemas'

/** The name of a person in the open conversation, from the number of a JID or of a mention. */
export function useParticipantName(): (user: string) => string | undefined {
  const { t } = useTranslation('chat')
  const people = useAtomValue(chatParticipantsAtom)
  return useCallback(
    (user) => {
      const person = people.get(user)
      return person?.isMe ? t('you') : (person?.name ?? undefined)
    },
    [people, t],
  )
}

/**
 * The name to show for the author of a message in the open group: from the contacts, else the one
 * they use in WhatsApp (`pushName`), else the number.
 */
export function usePersonName() {
  const participantName = useParticipantName()
  return (jid: string | null, pushName: string | null = null) =>
    isPerson(jid) ? (participantName(jidUser(jid)) ?? pushName ?? jidLabel(jid)) : pushName
}

/** The author of a message, in a group or in a private chat with `contactName`. */
export function useSenderName() {
  const { t } = useTranslation('chat')
  const personName = usePersonName()
  const group = useAtomValue(selectedChatIsGroupAtom)
  return ({ fromMe, sender }: Pick<MessageDTO, 'fromMe' | 'sender'>, contactName: string) =>
    fromMe ? t('you') : ((group ? personName(sender.jid, sender.name) : sender.name) ?? contactName)
}
