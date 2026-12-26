import { toast } from 'sonner'
import { z } from 'zod'
import { t } from '@/i18n'
import type { Mention } from './mentions'

export const chatDraftStorageKey = 'zappaz.chat.drafts'
export const chatDraftMentionStorageKey = 'zappaz.chat.draft-mentions'
const draftsSchema = z.record(z.string(), z.string().max(4096))
const mentionsSchema: z.ZodType<Record<string, Mention[]>> = z.record(
  z.string(),
  z.array(z.object({ jid: z.string(), label: z.string() })),
)

function reportStorageError(error: unknown) {
  console.error('Could not access chat draft storage', error)
  toast.error(t('chat:status.draftsFailed'), { id: 'chat-draft-storage-error' })
}

function recordStorage<T>(schema: z.ZodType<Record<string, T>>) {
  return {
    getItem(key: string, initialValue: Record<string, T>): Record<string, T> {
      try {
        if (typeof sessionStorage === 'undefined') return initialValue
        const stored = sessionStorage.getItem(key)
        return stored === null ? initialValue : schema.parse(JSON.parse(stored))
      } catch (error) {
        reportStorageError(error)
        return initialValue
      }
    },
    setItem(key: string, value: Record<string, T>): void {
      try {
        if (typeof sessionStorage === 'undefined') return
        if (Object.keys(value).length) sessionStorage.setItem(key, JSON.stringify(value))
        else sessionStorage.removeItem(key)
      } catch (error) {
        reportStorageError(error)
      }
    },
    removeItem(key: string): void {
      try {
        if (typeof sessionStorage === 'undefined') return
        sessionStorage.removeItem(key)
      } catch (error) {
        reportStorageError(error)
      }
    },
  }
}

export const chatDraftStorage = recordStorage(draftsSchema)
export const chatDraftMentionStorage = recordStorage(mentionsSchema)
