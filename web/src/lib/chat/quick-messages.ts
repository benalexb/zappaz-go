import { z } from 'zod'
import { t } from '@/i18n'

export const quickMessageFormSchema = z.object({
  name: z
    .string()
    .trim()
    .min(1, { error: () => t('chat:quickMessages.nameRequired') })
    .max(60, { error: () => t('chat:quickMessages.nameTooLong') }),
  command: z
    .string()
    .trim()
    .toLowerCase()
    .min(1, { error: () => t('chat:quickMessages.commandRequired') })
    .max(40, { error: () => t('chat:quickMessages.commandTooLong') })
    .regex(/^[a-z0-9][a-z0-9_-]*$/, { error: () => t('chat:quickMessages.commandInvalid') }),
  message: z
    .string()
    .min(1, { error: () => t('chat:quickMessages.messageRequired') })
    .max(4096, { error: () => t('chat:quickMessages.messageTooLong') })
    .refine((value) => value.trim().length > 0, {
      error: () => t('chat:quickMessages.messageRequired'),
    }),
})
export const quickMessageSchema = z.object({
  id: z.uuid(),
  sessionId: z.string(),
  name: z.string(),
  command: z.string(),
  message: z.string(),
  createdAt: z.iso.datetime(),
  updatedAt: z.iso.datetime(),
})
export type QuickMessage = z.infer<typeof quickMessageSchema>
export type QuickMessageInput = z.infer<typeof quickMessageFormSchema>

// Only a standalone slash command opens suggestions; URLs and ordinary text stay untouched.
export function quickMessageSearch(draft: string): string | null {
  return /^\/([^\s/]*)$/.exec(draft)?.[1] ?? null
}
export function filterQuickMessages(messages: QuickMessage[], search: string) {
  const normalize = (value: string) =>
    value
      .normalize('NFD')
      .replace(/\p{Diacritic}/gu, '')
      .toLowerCase()
  const query = normalize(search.replace(/^\//, ''))
  return messages.filter((item) => normalize(`${item.command} ${item.name}`).includes(query))
}
