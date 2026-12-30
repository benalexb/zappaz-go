import { toast } from 'sonner'
import { z } from 'zod'
import { t } from '@/i18n'
import type { Mention } from './mentions'

export const chatDraftStorageKey = 'zappaz.chat.drafts'
export const chatDraftMentionStorageKey = 'zappaz.chat.draft-mentions'
export const chatDraftTranslationStorageKey = 'zappaz.chat.draft-translations'
// A translation can be longer than a message can be, and then the person shortens it.
const draftsSchema = z.record(z.string(), z.string().max(65_536))
const mentionsSchema: z.ZodType<Record<string, Mention[]>> = z.record(
  z.string(),
  z.array(z.object({ jid: z.string(), label: z.string() })),
)

/** The draft is a translation that the person checks before it is sent. */
export interface DraftTranslation {
  /** What the person typed. */
  original: string
  language: string
  /** The text was in this language already. */
  same: boolean
}
const translationsSchema: z.ZodType<Record<string, DraftTranslation>> = z.record(
  z.string(),
  z.object({ original: z.string(), language: z.string(), same: z.boolean() }),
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
export const chatDraftTranslationStorage = recordStorage(translationsSchema)

/** The next person who signs in with this tab must not get anything of the drafts. */
export function clearChatDrafts() {
  chatDraftStorage.removeItem(chatDraftStorageKey)
  chatDraftMentionStorage.removeItem(chatDraftMentionStorageKey)
  chatDraftTranslationStorage.removeItem(chatDraftTranslationStorageKey)
}
