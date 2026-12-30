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
/** Sends a short request to the provider. It can take up to a minute. */
export async function testAiConnection(id: string) {
  await request(`${one(id)}/test`, { method: 'POST' })
}
