import '../support/pt-br'
import { QueryClient } from '@tanstack/react-query'
import { AxiosError } from 'axios'
import { createStore, Provider } from 'jotai'
import { queryClientAtom } from 'jotai-tanstack-query'
import { createRoot } from 'react-dom/client'
import { MemoryRouter } from 'react-router'
import { chatConnectionStatusAtom, chatSessionStateAtom, chatSubscribedAtom, chatSubscribedSessionIdAtom } from '../../src/atoms/chat-cache'
import { mediaKeys } from '../../src/atoms/media'
import { quickMessageKeys } from '../../src/atoms/quick-messages'
import { chatSessionIdAtom, selectedChatIdAtom } from '../../src/atoms/ui'
import { TooltipProvider } from '../../src/components/ui/tooltip'
import { api } from '../../src/lib/api-client'
import type { MessageDTO } from '../../src/lib/chat/schemas'
import ChatPage from '../../src/pages/chat-page'
import { mockConversations, mockMessage, mockSessionId } from './mock-data'

const [a, b] = mockConversations
const at = (value: number) => new Date(Date.UTC(2026, 0, 1) + value * 60000).toISOString()
const make = (id: string, base: number, from: number, to: number) => Array.from({ length: to - from }, (_, i) => mockMessage(base + from + i, id, { type: 'text', text: `${id === a.id ? 'A' : 'B'}${from + i};`, orderAt: at(from + i), sentAt: at(from + i) }))
const server: Record<string, MessageDTO[]> = { [a.id]: make(a.id, 10000, 100, 120), [b.id]: make(b.id, 20000, 100, 270) }
const requests: string[] = []
let finish: ((status: number, body: unknown) => void) | undefined
api.defaults.adapter = async (config) => {
  const url = config.url ?? ''
  const reply = (data: unknown) => ({ data: { status: 'success', ...(data as object) }, status: 200, statusText: 'OK', headers: {}, config })
  if (url.endsWith('/messages/older')) {
    requests.push(`POST older ${url.includes(a.id) ? 'A' : 'B'}`)
    return await new Promise((resolve, reject) => {
      finish = (status, body) => status === 200 ? resolve(reply({ data: body })) : reject(new AxiosError('x', String(status), config, undefined, { data: body, status, statusText: '', headers: {}, config }))
    })
  }
  if (url.endsWith('/messages')) {
    const id = url.includes(a.id) ? a.id : b.id
    const before = config.params?.before ? Number(config.params.before) : Number.POSITIVE_INFINITY
    const all = server[id].filter((_, i) => i < before)
    const data = all.slice(-50)
    const more = all.length > 50
    requests.push(`GET ${id === a.id ? 'A' : 'B'} before=${config.params?.before ?? '-'}`)
    await new Promise(resolve => setTimeout(resolve, 15))
    return reply({ data, page: { hasMore: more, nextCursor: more ? String(all.length - 50) : null }, boundaries: { first: null, last: null } })
  }
  const page = { nextCursor: null, hasMore: false }
  if (url.endsWith('/conversations')) return reply({ data: [a, b].map(({ messages: _messages, ...item }) => item), page })
  if (url.includes('/conversations/')) { const { messages: _messages, ...item } = url.includes(a.id) ? a : b; return reply({ data: item }) }
  return reply({ data: [], page })
}
const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
client.setQueryData(quickMessageKeys.list(mockSessionId), [])
client.setQueryData(mediaKeys.limits, { maxFileSizeMb: 10, maxFileSizeBytes: 10 * 1024 * 1024 })
const store = createStore()
store.set(queryClientAtom, client)
store.set(chatSessionIdAtom, mockSessionId)
store.set(chatSubscribedSessionIdAtom, mockSessionId)
store.set(chatSubscribedAtom, true)
store.set(chatConnectionStatusAtom, 'open')
store.set(chatSessionStateAtom, { connected: true, enabled: true, syncStatus: 'idle' })
store.set(selectedChatIdAtom, a.id)

const wait = async (predicate: () => unknown, label: string) => { for (let i = 0; i < 150; i++) { if (predicate()) return; await new Promise(resolve => setTimeout(resolve, 20)) } throw new Error(label) }
const pause = () => new Promise(resolve => setTimeout(resolve, 200))
const equal = (got: unknown, want: unknown, label: string) => { if (JSON.stringify(got) !== JSON.stringify(want)) throw new Error(`${label}: ${JSON.stringify(got)}, want ${JSON.stringify(want)}`) }
const button = (text: string) => Array.from(document.querySelectorAll('button')).find(item => item.textContent === text)
const ask = 'Buscar mensagens anteriores no celular'
const shown = () => {
  const items = document.querySelectorAll('section[aria-label^="Histórico de "] [data-message-id]')
  return `${items.length} from ${items[0]?.textContent?.match(/([AB]\d+);/)?.[1]}`
}
async function run() {
  const root = createRoot(document.getElementById('root')!)
  root.render(<Provider store={store}><MemoryRouter><TooltipProvider><ChatPage /></TooltipProvider></MemoryRouter></Provider>)
  await wait(() => button(ask), 'ask button')
  equal(shown(), '20 from A100', 'stored messages')
  button(ask)!.click()
  await wait(() => finish, 'request')
  server[a.id] = [...make(a.id, 10000, 50, 100), ...server[a.id]]
  finish!(200, { imported: 50, hasMore: true })
  await wait(() => shown() === '70 from A50' && button(ask)?.ariaDisabled === 'false', 'the older messages')

  // The user opens another conversation during the wait. The answer must not load anything there.
  finish = undefined
  button(ask)!.click()
  await wait(() => finish, 'second request')
  store.set(selectedChatIdAtom, b.id)
  await wait(() => shown() === '50 from B220', 'the other conversation')
  await pause()
  requests.length = 0
  server[a.id] = [...make(a.id, 10000, 0, 50), ...server[a.id]]
  finish!(200, { imported: 50, hasMore: false })
  await pause()
  equal(shown(), '50 from B220', 'the other conversation after the answer')
  equal(requests.filter(request => request.includes('B')), [], 'requests for the other conversation')
  // The first conversation leads to the new messages when the user returns.
  store.set(selectedChatIdAtom, a.id)
  await wait(() => shown().includes(' from A') && button('Carregar mensagens anteriores'), 'the new messages')
  root.unmount(); document.body.textContent = 'ok'
}
run().catch(error => { document.body.textContent = `FAIL: ${String(error)}` })
