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
      .toLocaleUpperCase('pt-BR') || '?'
  )
}

export function formatMessageTime(date: string) {
  return new Intl.DateTimeFormat('pt-BR', {
    hour: '2-digit',
    minute: '2-digit',
  }).format(new Date(date))
}

export function formatMessageDay(date: string) {
  return new Intl.DateTimeFormat('pt-BR', {
    day: 'numeric',
    month: 'long',
    year: 'numeric',
  }).format(new Date(date))
}
