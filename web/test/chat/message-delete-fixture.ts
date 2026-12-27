import '../support/pt-br'
import { mock } from 'bun:test'
import { strict as assert } from 'node:assert'
import { QueryClient } from '@tanstack/react-query'
import { createStore } from 'jotai/vanilla'
import { queryClientAtom } from 'jotai-tanstack-query'
import { ApiError } from '../../src/lib/api-error.ts'

const notices: string[] = []
let failure: Error
mock.module('../../src/services/chat.ts', () => ({
  deleteChatMessage: async () => {
    throw failure
  },
  editChatMessage: async () => {
    throw new Error('unexpected request')
  },
}))
mock.module('sonner', () => ({ toast: { error: (s: string) => notices.push(s) } }))
const { deleteChatMessageMutationAtom } = await import('../../src/atoms/chat-message-actions.ts')
const store = createStore()
store.set(queryClientAtom, new QueryClient())
const unsubscribe = store.sub(deleteChatMessageMutationAtom, () => {})
const refused = 'Não foi possível apagar a mensagem para todos.'
const unconfirmed = 'Exclusão não confirmada. Confira o histórico antes de tentar novamente.'
for (const [error, notice] of [
  [new ApiError('Session is disconnected', 409), refused],
  [new ApiError('WhatsApp deletion could not be confirmed', 502), unconfirmed],
  [new Error('Network Error'), unconfirmed],
] as const) {
  failure = error
  const target = { sessionId: 's', conversationId: 'c', id: 'm' }
  await assert.rejects(store.get(deleteChatMessageMutationAtom).mutateAsync(target), error)
  assert.equal(notices.pop(), notice)
}
assert.deepEqual(notices, [])
unsubscribe()
process.exit(0)
