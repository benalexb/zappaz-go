import { expect, test } from 'bun:test'
import { QueryClient } from '@tanstack/react-query'
import { createStore } from 'jotai'
import { queryClientAtom } from 'jotai-tanstack-query'
import { createAiConnectionAtom, updateAiConnectionAtom } from '../../src/atoms/ai-connections'
import { api } from '../../src/lib/api-client'

const secret = 'sk-secret'

test('the key of an AI provider does not stay in memory after the dialog closes', async () => {
  const before = api.defaults.adapter
  const bodies: unknown[] = []
  api.defaults.adapter = async (config) => {
    if (config.method === 'patch') throw new Error('offline')
    bodies.push(JSON.parse(config.data))
    return { data: { status: 'success', data: {} }, status: 201, statusText: '', headers: {}, config }
  }
  try {
    const client = new QueryClient()
    const store = createStore()
    store.set(queryClientAtom, client)
    const stop = [store.sub(createAiConnectionAtom, () => {}), store.sub(updateAiConnectionAtom, () => {})]
    const held = () => JSON.stringify(client.getMutationCache().getAll().map(({ state }) => state)).includes(secret)

    await store.get(createAiConnectionAtom).mutateAsync({ provider: 'openai', apiKey: secret, model: 'm' })
    await store.get(updateAiConnectionAtom).mutateAsync({ id: 'a1', changes: { apiKey: secret } }).catch(() => {})
    expect(bodies).toEqual([{ provider: 'openai', apiKey: secret, model: 'm' }])
    expect(held()).toBe(true)
    // What the dialog does when it closes, after a success and after a failure.
    store.get(createAiConnectionAtom).reset()
    store.get(updateAiConnectionAtom).reset()
    await Bun.sleep(10)
    expect(held()).toBe(false)
    expect(JSON.stringify([store.get(createAiConnectionAtom).variables, store.get(updateAiConnectionAtom).variables])).not.toContain(secret)
    for (const end of stop) end()
  } finally { api.defaults.adapter = before }
})
