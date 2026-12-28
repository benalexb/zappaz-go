import { z } from 'zod'
import { t } from '@/i18n'
import { request } from '@/lib/api-client'
import {
  contactSchema,
  conversationSchema,
  type LibraryKind,
  libraryEntrySchema,
  libraryPageSchema,
  type MediaDTO,
  mediaEntrySchema,
  mediaPageSchema,
  memberSchema,
  messagePageSchema,
  messageSchema,
  pageSchema,
  readableEntries,
  successSchema,
} from '@/lib/chat/schemas'

const scope = (sessionId: string) => `/api/v1/session/${encodeURIComponent(sessionId)}`
const conversationPath = (sessionId: string, conversationId: string) =>
  `${scope(sessionId)}/conversations/${encodeURIComponent(conversationId)}`

export async function getChatConversations(
  sessionId: string,
  params: { q?: string; cursor?: string; limit?: number; labelId?: string } = {},
  signal?: AbortSignal,
) {
  return pageSchema(conversationSchema).parse(
    readableEntries(
      conversationSchema,
      await request<unknown>(`${scope(sessionId)}/conversations`, { params, signal }),
    ),
  )
}
const olderMessagesSchema = successSchema(
  z.object({ imported: z.number().int().nonnegative(), hasMore: z.boolean() }),
)
/** Asks the phone for the messages before the oldest stored one. It can take 30 seconds. */
export async function fetchOlderChatMessages(sessionId: string, conversationId: string) {
  return olderMessagesSchema.parse(
    await request<unknown>(`${conversationPath(sessionId, conversationId)}/messages/older`, {
      method: 'POST',
    }),
  ).data
}
export async function getChatContacts(
  sessionId: string,
  params: { q?: string; cursor?: string; limit?: number } = {},
  signal?: AbortSignal,
) {
  return pageSchema(contactSchema).parse(
    readableEntries(
      contactSchema,
      await request<unknown>(`${scope(sessionId)}/contacts`, { params, signal }),
    ),
  )
}
export async function refreshChatContactAvatar(sessionId: string, contactId: string) {
  return successSchema(contactSchema).parse(
    await request<unknown>(`${scope(sessionId)}/contacts/${encodeURIComponent(contactId)}/avatar`, {
      method: 'POST',
    }),
  ).data
}
export async function findSavedChatContact(
  sessionId: string,
  phoneNumber: string,
  signal?: AbortSignal,
) {
  let cursor: string | undefined
  do {
    const page = await getChatContacts(sessionId, { q: phoneNumber, cursor }, signal)
    const contact = page.data.find((item) => item.isSaved && item.phoneNumber === phoneNumber)
    if (contact) return contact
    cursor = page.page.hasMore ? (page.page.nextCursor ?? undefined) : undefined
  } while (cursor)
  return null
}
export const contactNameSchema = z.object({
  name: z
    .string()
    .trim()
    .min(1, { error: () => t('chat:contacts.nameRequired') })
    .max(200, { error: () => t('chat:contacts.nameTooLong') }),
  email: z
    .string()
    .trim()
    .max(254, { error: () => t('chat:contacts.emailTooLong') })
    .pipe(z.union([z.email({ error: () => t('chat:contacts.emailInvalid') }), z.literal('')]))
    .optional(),
  annotations: z
    .string()
    .trim()
    .max(5000, { error: () => t('chat:contacts.notesTooLong') })
    .optional(),
})
export const saveChatContactSchema = contactNameSchema.extend({
  phoneNumber: z
    .string()
    .max(40)
    .transform((value) => value.replace(/[+\s()-]/g, ''))
    .pipe(z.string().regex(/^[1-9]\d{6,14}$/, { error: () => t('chat:contacts.phoneInvalid') })),
})
export async function saveChatContact(
  sessionId: string,
  input: z.infer<typeof saveChatContactSchema>,
) {
  return successSchema(contactSchema).parse(
    await request<unknown>(`${scope(sessionId)}/contacts`, {
      method: 'POST',
      body: saveChatContactSchema.parse(input),
    }),
  ).data
}
export async function updateChatContact(
  sessionId: string,
  contactId: string,
  input: z.infer<typeof contactNameSchema>,
  save = false,
) {
  return successSchema(contactSchema).parse(
    await request<unknown>(`${scope(sessionId)}/contacts/${encodeURIComponent(contactId)}`, {
      method: save ? 'PUT' : 'PATCH',
      body: contactNameSchema.parse(input),
    }),
  ).data
}
export async function deleteChatContact(sessionId: string, contactId: string) {
  return successSchema(contactSchema).parse(
    await request<unknown>(`${scope(sessionId)}/contacts/${encodeURIComponent(contactId)}`, {
      method: 'DELETE',
    }),
  ).data
}
export async function getChatConversation(
  sessionId: string,
  conversationId: string,
  signal?: AbortSignal,
) {
  return successSchema(conversationSchema).parse(
    await request<unknown>(conversationPath(sessionId, conversationId), { signal }),
  ).data
}
export async function openChatConversation(
  sessionId: string,
  input: { contactId: string } | { phoneNumber: string },
) {
  return successSchema(conversationSchema).parse(
    await request<unknown>(`${scope(sessionId)}/conversations`, { method: 'POST', body: input }),
  ).data
}
export async function getChatMembers(sessionId: string, conversationId: string) {
  return successSchema(z.array(memberSchema)).parse(
    await request<unknown>(`${conversationPath(sessionId, conversationId)}/members`),
  ).data
}
const deletionResultSchema = successSchema(
  z.object({ conversationId: z.uuid(), mediaCleanup: z.enum(['complete', 'pending']) }),
)
export async function deleteChatConversation(sessionId: string, conversationId: string) {
  return deletionResultSchema.parse(
    await request<unknown>(conversationPath(sessionId, conversationId), { method: 'DELETE' }),
  ).data
}
export async function getChatMessages(
  sessionId: string,
  conversationId: string,
  params: { before?: string; after?: string; limit?: number } = {},
  signal?: AbortSignal,
) {
  if (params.before && params.after) throw new Error('Use either before or after, not both')
  return messagePageSchema.parse(
    readableEntries(
      messageSchema,
      await request<unknown>(`${conversationPath(sessionId, conversationId)}/messages`, {
        params,
        signal,
      }),
    ),
  )
}
export async function getChatMessage(
  sessionId: string,
  conversationId: string,
  messageRecordId: string,
  signal?: AbortSignal,
) {
  return successSchema(messageSchema).parse(
    await request<unknown>(
      `${conversationPath(sessionId, conversationId)}/messages/${encodeURIComponent(messageRecordId)}`,
      { signal },
    ),
  ).data
}
export async function deleteChatMessage(
  sessionId: string,
  conversationId: string,
  messageRecordId: string,
) {
  return successSchema(messageSchema).parse(
    await request<unknown>(
      `${conversationPath(sessionId, conversationId)}/messages/${encodeURIComponent(messageRecordId)}`,
      { method: 'DELETE' },
    ),
  ).data
}
export const editChatMessageSchema = z.strictObject({
  text: z
    .string()
    .min(1, { error: () => t('chat:edit.required') })
    .max(65536, { error: () => t('chat:edit.tooLong') })
    .refine((value) => value.trim().length > 0, { error: () => t('chat:edit.required') }),
  mentions: z.array(z.string()).optional(),
})
export async function editChatMessage(
  sessionId: string,
  conversationId: string,
  messageRecordId: string,
  input: z.infer<typeof editChatMessageSchema>,
) {
  return successSchema(messageSchema).parse(
    await request<unknown>(
      `${conversationPath(sessionId, conversationId)}/messages/${encodeURIComponent(messageRecordId)}`,
      { method: 'PATCH', body: editChatMessageSchema.parse(input) },
    ),
  ).data
}

export const sendChatTextSchema = z.object({
  text: z
    .string()
    .min(1)
    .max(4096)
    .refine((value) => value.trim().length > 0),
  clientRequestId: z.uuid(),
  replyToMessageRecordId: z.uuid().nullable().optional(),
  mentions: z.array(z.string()).optional(),
})
export async function sendChatText(
  sessionId: string,
  conversationId: string,
  body: z.infer<typeof sendChatTextSchema>,
) {
  return successSchema(messageSchema).parse(
    await request<unknown>(`${conversationPath(sessionId, conversationId)}/messages/text`, {
      method: 'POST',
      body: sendChatTextSchema.parse(body),
    }),
  ).data
}
export async function sendChatMedia(sessionId: string, conversationId: string, body: FormData) {
  return successSchema(messageSchema).parse(
    await request<unknown>(`${conversationPath(sessionId, conversationId)}/messages/media`, {
      method: 'POST',
      body,
      headers: { 'Content-Type': undefined },
    }),
  ).data
}
export async function markChatRead(
  sessionId: string,
  conversationId: string,
  lastReadMessageRecordId: string,
) {
  return successSchema(conversationSchema).parse(
    await request<unknown>(`${conversationPath(sessionId, conversationId)}/read`, {
      method: 'POST',
      body: { lastReadMessageRecordId },
    }),
  ).data
}
export async function setChatConversationReadState(
  sessionId: string,
  conversationId: string,
  read: boolean,
) {
  return successSchema(conversationSchema).parse(
    await request<unknown>(`${conversationPath(sessionId, conversationId)}/read-state`, {
      method: 'PATCH',
      body: { read },
    }),
  ).data
}
export async function getChatMedia(
  sessionId: string,
  conversationId: string,
  params: { cursor?: string; kind?: MediaDTO['kind'] | 'gallery'; limit?: number } = {},
  signal?: AbortSignal,
) {
  return mediaPageSchema.parse(
    readableEntries(
      mediaEntrySchema,
      await request<unknown>(`${conversationPath(sessionId, conversationId)}/media`, {
        params,
        signal,
      }),
    ),
  )
}
export async function getChatLibrary(
  sessionId: string,
  params: {
    kind?: LibraryKind | 'all'
    conversationId?: string
    cursor?: string
    limit?: number
  } = {},
  signal?: AbortSignal,
) {
  return libraryPageSchema.parse(
    readableEntries(
      libraryEntrySchema,
      await request<unknown>(`${scope(sessionId)}/library`, { params, signal }),
    ),
  )
}
export type MediaContentRequest = Pick<
  MediaDTO,
  'sessionId' | 'conversationId' | 'id' | 'contentPath'
>
export async function getChatMediaContent(
  media: MediaContentRequest,
  signal: AbortSignal,
): Promise<Blob> {
  const expectedPath = `${conversationPath(media.sessionId, media.conversationId)}/media/${encodeURIComponent(media.id)}/content`
  if (media.contentPath !== expectedPath)
    throw new Error('Media path is outside the conversation scope')
  return request<Blob>(expectedPath, { signal, responseType: 'blob' })
}
