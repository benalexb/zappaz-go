import { atom } from 'jotai'
import { ApiError } from '@/lib/api-error'
import type { MessageDTO } from '@/lib/chat/schemas'
import type { Transcript } from '@/lib/chat/translation'
import type { ChatMessage } from '@/lib/chat/types'
import { transcribeMessage } from '@/services/chat-translation'
import { selectedChatAtom } from './chat-cache'

/** `asked` tells that the person asked for it in this tab. An empty text means that nobody speaks. */
export type TranscriptEntry =
  | { state: 'pending' }
  | { state: 'done'; text: string; asked: boolean }
  | { state: 'failed'; code: string | null }

/** By message, because a recording does not change. `null`: not known. */
export const chatTranscriptsAtom = atom<Record<string, TranscriptEntry | null>>({})

/** A voice message with a transcript has it as its text, and the rest of the app treats it like any other text. */
export type SpokenMessage = ChatMessage & { asked?: boolean }
const withTranscript = (message: ChatMessage, entry: TranscriptEntry | null): SpokenMessage =>
  entry?.state === 'done' && !message.deletedAt
    ? { ...message, text: entry.text, asked: entry.asked }
    : message

export const spokenMessageAtom = (message: ChatMessage) =>
  atom((get) => withTranscript(message, get(chatTranscriptsAtom)[message.id] ?? null))
export const spokenMessagesAtom = atom((get): readonly SpokenMessage[] | undefined => {
  const messages: readonly ChatMessage[] | undefined = get(selectedChatAtom)?.messages
  const transcripts = get(chatTranscriptsAtom)
  return messages?.map((message) => withTranscript(message, transcripts[message.id] ?? null))
})

export const applyTranscriptsAtom = atom(null, (_get, set, transcripts: readonly Transcript[]) =>
  set(chatTranscriptsAtom, (all) => {
    const next = { ...all }
    for (const { messageId, text } of transcripts) {
      const known = all[messageId]
      const asked = known?.state === 'pending' || (known?.state === 'done' && known.asked)
      next[messageId] = { state: 'done', text, asked }
    }
    return next
  }),
)

/** As for translations: more requests would take the few connections of the browser. The server has the same limit. */
const maxRequests = 2
const requestsAtom = atom(0)
const queueAtom = atom<readonly MessageDTO[]>([])

/** Turns a voice message into text. The person can go on, and also open another chat. */
export const transcribeAtom = atom(null, (get, set, message: MessageDTO) => {
  const state = get(chatTranscriptsAtom)[message.id]?.state
  if (state === 'pending' || state === 'done') return
  set(chatTranscriptsAtom, (all) => ({ ...all, [message.id]: { state: 'pending' } }))
  set(queueAtom, (queue) => [...queue, message])
  if (get(requestsAtom) < maxRequests) void set(workAtom)
})

/** Takes one message after the other, until none waits. */
const workAtom = atom(null, async (get, set) => {
  set(requestsAtom, (count) => count + 1)
  for (let [message] = get(queueAtom); message; [message] = get(queueAtom)) {
    set(queueAtom, (queue) => queue.slice(1))
    await set(requestAtom, message)
  }
  set(requestsAtom, (count) => count - 1)
})

const requestAtom = atom(null, async (get, set, message: MessageDTO) => {
  const { sessionId, conversationId, id } = message
  // Everything is forgotten when the person leaves the session.
  const isPending = () => get(chatTranscriptsAtom)[id]?.state === 'pending'
  if (!isPending()) return
  try {
    const transcript = await transcribeMessage(sessionId, conversationId, id)
    if (isPending()) set(applyTranscriptsAtom, [transcript])
  } catch (error) {
    const code = error instanceof ApiError ? (error.code ?? null) : null
    if (!(error instanceof ApiError)) console.error('Transcription failed:', error)
    // The WebSocket can bring the text when only the answer was lost.
    if (isPending())
      set(chatTranscriptsAtom, (all) => ({ ...all, [id]: { state: 'failed', code } }))
  }
})
