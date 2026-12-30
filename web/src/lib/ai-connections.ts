import { z } from 'zod'
import { t } from '@/i18n'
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

/** How a sentence names the provider. Another service has no name of its own, so it goes by its host. */
export const aiProviderName = ({ provider, baseUrl }: AiConnection) =>
  baseUrl ? baseUrl.replace(/^https:\/\/|\/.*$/g, '') : t(`account:ai.providers.${provider}`)

/** The model and the end of the key, because two connections can differ only in the key. */
export const aiConnectionDetail = ({ model, keyHint }: AiConnection) =>
  keyHint ? `${model}, …${keyHint}` : model

export type NewAiConnection = {
  provider: AiProvider
  apiKey: string
  model: string
  baseUrl?: string
}
export type AiConnectionChanges = { model?: string; apiKey?: string; translates?: true }
