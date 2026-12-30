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

export const spokenMessageAtom = (message: ChatMessage) => {
  // Of its own, so that the transcript of another message does not render this one.
  const entryAtom = atom((get) => get(chatTranscriptsAtom)[message.id] ?? null)
  return atom((get) => withTranscript(message, get(entryAtom)))
}
export const spokenMessagesAtom = atom((get): readonly SpokenMessage[] | undefined => {
  const messages: readonly ChatMessage[] | undefined = get(selectedChatAtom)?.messages
  const transcripts = get(chatTranscriptsAtom)
  return messages?.map((message) => withTranscript(message, transcripts[message.id] ?? null))
})

/** Whether the server can have something for it. */
export const isStored = (message: ChatMessage) => !message.deletedAt && !message.localStatus
export const transcriptKey = (message: ChatMessage) =>
  message.type === 'audio' ? message.id : null
export const transcriptsLoadingAtom = atom<Record<string, number>>({})
/** While the stored transcripts of the open chat are on their way, it is not known what can be translated. */
export const awaitsTranscriptsAtom = atom((get) => {
  const chat = get(selectedChatAtom)
  if (!chat) return false
  if (get(transcriptsLoadingAtom)[chat.id]) return true
  const known = get(chatTranscriptsAtom)
  const messages: readonly ChatMessage[] = chat.messages
  return messages.some(
    (message) => isStored(message) && message.type === 'audio' && !(message.id in known),
  )
})

export const applyTranscriptsAtom = atom(null, (_get, set, transcripts: readonly Transcript[]) =>
  set(chatTranscriptsAtom, (all) => {
    const next = { ...all }
    for (const { messageId, text } of transcripts) {
      const known = all[messageId]
      // A failure can be an answer that was lost, for example at a proxy.
      const asked = !!known && (known.state !== 'done' || known.asked)
      next[messageId] = { state: 'done', text, asked }
    }
    return next
  }),
)

/** As for translations: more requests would take the few connections of the browser. The server has the same limit. */
const maxRequests = 2
const requestsAtom = atom(0)
const queueAtom = atom<readonly { message: MessageDTO; entry: TranscriptEntry }[]>([])

/** Turns a voice message into text. The person can go on, and also open another chat. */
export const transcribeAtom = atom(null, (get, set, message: MessageDTO) => {
  const state = get(chatTranscriptsAtom)[message.id]?.state
  if (state === 'pending' || state === 'done') return
  const entry: TranscriptEntry = { state: 'pending' }
  set(chatTranscriptsAtom, (all) => ({ ...all, [message.id]: entry }))
  set(queueAtom, (queue) => [...queue, { message, entry }])
  if (get(requestsAtom) < maxRequests) void set(workAtom)
})

/** Takes one message after the other, until none waits. */
const workAtom = atom(null, async (get, set) => {
  set(requestsAtom, (count) => count + 1)
  for (let [next] = get(queueAtom); next; [next] = get(queueAtom)) {
    set(queueAtom, (queue) => queue.slice(1))
    await set(requestAtom, next.message, next.entry)
  }
  set(requestsAtom, (count) => count - 1)
})

const requestAtom = atom(null, async (get, set, message: MessageDTO, entry: TranscriptEntry) => {
  const { sessionId, conversationId, id } = message
  // Everything is forgotten when the person leaves the session, and they can come back and ask again.
  const isPending = () => get(chatTranscriptsAtom)[id] === entry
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
