import { request } from '@/lib/api-client'
import { successSchema } from '@/lib/chat/schemas'
import {
  type TranslationSettings,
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
  changes: Partial<TranslationSettings>,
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
