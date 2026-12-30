import { z } from 'zod'
// Several chunks import this file, and one of them can run before main.tsx.
import '@/configure-zod'

export const aiProviders = ['openrouter', 'openai', 'anthropic', 'compatible'] as const
export type AiProvider = (typeof aiProviders)[number]

/** The model that the form suggests: small, cheap and good enough for short messages. */
export const defaultAiModels: Record<AiProvider, string> = {
  openrouter: 'anthropic/claude-haiku-5.5',
  openai: 'gpt-6-luna',
  anthropic: 'claude-haiku-5-5',
  // Every service has its own models.
  compatible: '',
}

export const aiConnectionSchema = z.object({
  id: z.string(),
  provider: z.enum(aiProviders),
  /** Only for `compatible`. */
  baseUrl: z.string().nullable(),
  /** The last characters of the key, or nothing for a short one. The key itself never comes back. */
  keyHint: z.string(),
  model: z.string(),
  translates: z.boolean(),
  /** The server can no longer read the key, so it has to be entered again. */
  needsKey: z.boolean(),
})
export type AiConnection = z.infer<typeof aiConnectionSchema>

export type NewAiConnection = {
  provider: AiProvider
  apiKey: string
  model: string
  baseUrl?: string
}
export type AiConnectionChanges = { model?: string; apiKey?: string; translates?: true }
