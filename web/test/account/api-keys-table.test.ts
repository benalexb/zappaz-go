import { describe, expect, test } from 'bun:test'
import { QueryClient } from '@tanstack/react-query'
import { createStore, Provider } from 'jotai'
import { queryClientAtom } from 'jotai-tanstack-query'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { apiKeyKeys } from '../../src/atoms/api-keys.ts'
import ApiKeysTable from '../../src/pages/api-keys/components/api-keys-table.tsx'

type Key = { name: string; enabled: boolean; expiresAt: string | null }

function key({ name, enabled, expiresAt }: Key, index: number) {
  return {
    id: `key-${index}`, name, start: 'zappaz_AbCdE', enabled, expiresAt,
    createdAt: '2026-06-01T12:00:00.000Z', updatedAt: '2026-06-01T12:00:00.000Z', lastRequest: null,
    permissions: { global: ['sessions'] }, metadata: { scope: 'global' },
  }
}

// One row per key, in order; the Status cell is the only badge in a row.
function statuses(keys: Key[]) {
  const store = createStore()
  const client = new QueryClient()
  store.set(queryClientAtom, client)
  client.setQueryData(apiKeyKeys.all, { apiKeys: keys.map(key), total: keys.length })
  client.setQueryData(['sessions', 'api-key-options'], [])
  const html = renderToStaticMarkup(createElement(Provider, { store }, createElement(ApiKeysTable)))
  return [...html.matchAll(/data-slot="badge"[^>]*>([^<]*)</g)].map((match) => match[1])
}

const past = new Date(Date.now() - 60_000).toISOString()
const future = new Date(Date.now() + 3_600_000).toISOString()

describe('status das chaves de API', () => {
  test('mostra Expirada, Ativa e Desativada conforme expiração e estado', () => {
    expect(statuses([
      { name: 'vencida', enabled: true, expiresAt: past },
      { name: 'ativa', enabled: true, expiresAt: future },
      { name: 'sem expiração', enabled: true, expiresAt: null },
      { name: 'desligada', enabled: false, expiresAt: null },
    ])).toEqual(['Expirada', 'Ativa', 'Ativa', 'Desativada'])
  })

  test('uma chave vencida e desativada aparece como Expirada', () => {
    expect(statuses([{ name: 'ambas', enabled: false, expiresAt: past }])).toEqual(['Expirada'])
  })
})
