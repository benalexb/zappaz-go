import { z } from 'zod'
import {
  type AiConnectionChanges,
  aiConnectionSchema,
  type NewAiConnection,
} from '@/lib/ai-connections'
import { request } from '@/lib/api-client'
import { successSchema } from '@/lib/chat/schemas'

const base = '/api/ai/connections'
const one = (id: string) => `${base}/${encodeURIComponent(id)}`

export async function getAiConnections(signal?: AbortSignal) {
  return successSchema(z.array(aiConnectionSchema)).parse(await request<unknown>(base, { signal }))
    .data
}
export async function createAiConnection(input: NewAiConnection) {
  await request(base, { method: 'POST', body: input })
}
export async function updateAiConnection(id: string, changes: AiConnectionChanges) {
  await request(one(id), { method: 'PATCH', body: changes })
}
export async function deleteAiConnection(id: string) {
  await request(one(id), { method: 'DELETE' })
}
/** The address at OpenRouter where the person allows Zappaz to have a key. */
export async function startOpenRouter() {
  const answer = await request<unknown>('/api/ai/openrouter/start', { method: 'POST' })
  return successSchema(z.object({ url: z.url({ protocol: /^https$/ }) })).parse(answer).data.url
}
export async function finishOpenRouter(input: {
  code: string
  state: string
  model: string
  transcriptionModel: string
}) {
  await request('/api/ai/openrouter/finish', { method: 'POST', body: input })
}
/** Sends a short request to the provider. It can take up to a minute. */
export async function testAiConnection(id: string) {
  await request(`${one(id)}/test`, { method: 'POST' })
}
