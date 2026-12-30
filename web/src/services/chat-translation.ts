import { z } from 'zod'
import { request } from '@/lib/api-client'
import { successSchema } from '@/lib/chat/schemas'
import {
  originalSchema,
  type TranslationChanges,
  transcriptSchema,
  translationSettingsSchema,
  translationsSchema,
} from '@/lib/chat/translation'

const base = (sessionId: string, conversationId: string) =>
  `/api/ai/session/${encodeURIComponent(sessionId)}/conversations/${encodeURIComponent(conversationId)}`

export async function getTranslationSettings(
  sessionId: string,
  conversationId: string,
  signal?: AbortSignal,
) {
  return successSchema(translationSettingsSchema).parse(
    await request<unknown>(`${base(sessionId, conversationId)}/settings`, { signal }),
  ).data
}
export async function updateTranslationSettings(
  sessionId: string,
  conversationId: string,
  changes: TranslationChanges,
) {
  return successSchema(translationSettingsSchema).parse(
    await request<unknown>(`${base(sessionId, conversationId)}/settings`, {
      method: 'PATCH',
      body: changes,
    }),
  ).data
}
/** Answers with what is stored, and asks the provider for the rest. It can take a minute or more. */
export async function translateMessages(
  sessionId: string,
  conversationId: string,
  input: { language: string; messageIds: string[] },
  signal?: AbortSignal,
) {
  return successSchema(translationsSchema).parse(
    await request<unknown>(`${base(sessionId, conversationId)}/translations`, {
      method: 'POST',
      body: input,
      signal,
    }),
  ).data
}
/** `null` means that the text can be sent as it is. */
export async function translateDraft(
  sessionId: string,
  conversationId: string,
  input: { language: string; text: string },
  signal: AbortSignal,
) {
  return successSchema(z.object({ text: z.string().nullable() })).parse(
    await request<unknown>(`${base(sessionId, conversationId)}/draft`, {
      method: 'POST',
      body: input,
      signal,
    }),
  ).data.text
}
/** The language of the latest received messages. `null` means that they do not show one. */
export async function suggestLanguage(sessionId: string, conversationId: string) {
  return successSchema(z.object({ language: z.string().nullable() })).parse(
    await request<unknown>(`${base(sessionId, conversationId)}/suggested-language`, {
      method: 'POST',
    }),
  ).data.language
}
export async function getOriginals(
  sessionId: string,
  conversationId: string,
  messageIds: string[],
) {
  return successSchema(z.array(originalSchema)).parse(
    await request<unknown>(`${base(sessionId, conversationId)}/originals`, {
      method: 'POST',
      body: { messageIds },
    }),
  ).data
}
export async function keepOriginal(
  sessionId: string,
  conversationId: string,
  messageId: string,
  text: string,
) {
  return successSchema(originalSchema).parse(
    await request<unknown>(
      `${base(sessionId, conversationId)}/originals/${encodeURIComponent(messageId)}`,
      { method: 'PUT', body: { text } },
    ),
  ).data
}
/** The stored text of those of the messages that have one. */
export async function getTranscripts(
  sessionId: string,
  conversationId: string,
  messageIds: string[],
) {
  return successSchema(z.array(transcriptSchema)).parse(
    await request<unknown>(`${base(sessionId, conversationId)}/transcripts`, {
      method: 'POST',
      body: { messageIds },
    }),
  ).data
}
/** Answers with what is stored, or asks the provider. It can take a minute or more. */
export async function transcribeMessage(
  sessionId: string,
  conversationId: string,
  messageId: string,
) {
  return successSchema(transcriptSchema).parse(
    await request<unknown>(
      `${base(sessionId, conversationId)}/transcripts/${encodeURIComponent(messageId)}`,
      { method: 'POST' },
    ),
  ).data
}
