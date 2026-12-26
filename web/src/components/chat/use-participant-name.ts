import { useAtomValue } from 'jotai'
import { useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import { chatParticipantsAtom } from '@/atoms/chat-members'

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
