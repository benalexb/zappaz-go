import type { ConversationDTO, MessageDTO } from './schemas'

export type ChatMessage = MessageDTO & { localStatus?: 'sending' | 'failed' | 'uncertain' }
export type ChatConversation = ConversationDTO & { messages: ChatMessage[] }

export function contactInitials(name: string): string {
  return (
    name
      .trim()
      .split(/\s+/)
      .slice(0, 2)
      .map((part) => part[0])
      .join('')
      .toUpperCase() || '?'
  )
}

/** Identifies the calendar day a person sees, whatever the language. Not for display. */
export function messageDay(message: Pick<MessageDTO, 'orderAt'>): string {
  return new Date(message.orderAt).toDateString()
}
