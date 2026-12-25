import { z } from 'zod'
import { t } from '@/i18n'

export const labelFormSchema = z.object({
  name: z
    .string()
    .trim()
    .min(1, { error: () => t('chat:labels.nameRequired') })
    .max(60, { error: () => t('chat:labels.nameTooLong') }),
  description: z
    .string()
    .trim()
    .max(500, { error: () => t('chat:labels.descriptionTooLong') }),
  color: z.string().regex(/^#[0-9a-f]{6}$/, { error: () => t('chat:labels.colorInvalid') }),
})
export const labelSchema = labelFormSchema.extend({ id: z.uuid(), sessionId: z.string().min(1) })
export type ChatLabel = z.infer<typeof labelSchema>
export type LabelInput = z.infer<typeof labelFormSchema>
/** The server accepts at most this many labels in one conversation. */
export const maxConversationLabels = 100
/** What the user changed: `true` adds the label and `false` removes it. */
export const labelChangesFormSchema = z.object({ changes: z.record(z.uuid(), z.boolean()) })
export type LabelChangesInput = z.infer<typeof labelChangesFormSchema>

export function getBulkLabelState(
  conversations: { labelIds: string[] }[],
  labelId: string,
): boolean | 'indeterminate' {
  const count = conversations.filter((conversation) =>
    conversation.labelIds.includes(labelId),
  ).length
  if (!count) return false
  return count === conversations.length ? true : 'indeterminate'
}

/** `key` is one of `labels.colors` in the chat catalog. */
export const labelColors = [
  { key: 'teal', value: '#14b8a6' },
  { key: 'cyan', value: '#06b6d4' },
  { key: 'blue', value: '#3b82f6' },
  { key: 'indigo', value: '#6366f1' },
  { key: 'violet', value: '#8b5cf6' },
  { key: 'purple', value: '#a855f7' },
  { key: 'pink', value: '#ec4899' },
  { key: 'rose', value: '#f43f5e' },
  { key: 'red', value: '#ef4444' },
  { key: 'orange', value: '#f97316' },
  { key: 'yellow', value: '#eab308' },
  { key: 'lime', value: '#84cc16' },
  { key: 'green', value: '#22c55e' },
  { key: 'emerald', value: '#10b981' },
  { key: 'brown', value: '#a16207' },
  { key: 'gray', value: '#737373' },
] as const
