import '../support/pt-br'
import { QueryClient } from '@tanstack/react-query'
import { Provider, createStore } from 'jotai'
import { queryClientAtom } from 'jotai-tanstack-query'
import { createRoot } from 'react-dom/client'
import { MemoryRouter } from 'react-router'
import AiConnections from '../../src/components/account/ai-connections'

// Shows the section alone, so that a test can look into the memory of its requests.
const client = new QueryClient()
const store = createStore()
store.set(queryClientAtom, client)
Object.assign(window, { heldByMutations: () => JSON.stringify(client.getMutationCache().getAll().map(({ state }) => state)) })
createRoot(document.getElementById('root')!).render(<Provider store={store}><MemoryRouter><AiConnections /></MemoryRouter></Provider>)
