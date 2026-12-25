import { afterAll, describe, expect, test } from 'bun:test'
import { QueryClient } from '@tanstack/react-query'
import { createStore, Provider } from 'jotai'
import { queryClientAtom } from 'jotai-tanstack-query'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import ConversationList from '../../src/components/chat/conversation-list.tsx'
import MessageComposer from '../../src/components/chat/message-composer.tsx'
import MessageBubble from '../../src/components/chat/message-bubble.tsx'
import MessageReply from '../../src/components/chat/messages/message-reply.tsx'
import { chatRepliesAtom } from '../../src/atoms/ui.ts'
import { activateLocale, i18n } from '../../src/i18n'
import { messageText } from '../../src/lib/chat/message-text.ts'
import type { MessageDTO } from '../../src/lib/chat/schemas.ts'
import en from '../../src/locales/en'
import es from '../../src/locales/es'
import ptBR from '../../src/locales/pt-BR'
import { mockConversations, mockMessage } from './mock-data.ts'

const bundles = { en, es, 'pt-BR': ptBR }
type Locale = keyof typeof bundles
const { id: conversationId } = mockConversations[0]
const location = { latitude: 1, longitude: 2, name: null, address: null, thumbnail: null, ended: true }
const system = (overrides: Partial<NonNullable<MessageDTO['system']>>) => ({ kind: 'block_contact' as const, duration: null, blocked: null, ...overrides })

afterAll(() => activateLocale('pt-BR', ptBR))

const bubble = (message: MessageDTO) => renderToStaticMarkup(createElement(MessageBubble, { message }))
const row = (message: MessageDTO) => {
  const store = createStore()
  store.set(queryClientAtom, new QueryClient({ defaultOptions: { queries: { enabled: false, retry: false } } }))
  const conversations = [{ ...mockConversations[0], lastMessage: message, messages: [message] }]
  return renderToStaticMarkup(createElement(Provider, { store },
    createElement(MemoryRouter, null, createElement(ConversationList, { conversations, selectedId: null, onSelect: () => {} }))))
}
const replying = (message: MessageDTO) => {
  const store = createStore()
  store.set(queryClientAtom, new QueryClient({ defaultOptions: { queries: { enabled: false, retry: false } } }))
  store.set(chatRepliesAtom, { draft: message })
  return renderToStaticMarkup(createElement(Provider, { store },
    createElement(MessageComposer, { draftKey: 'draft', onSend: () => true, onAttach: () => true })))
}
const quote = (message: MessageDTO, loaded: boolean) => renderToStaticMarkup(createElement(MessageReply, {
  reply: { messageRecordId: null, messageId: message.messageId, senderJid: null, type: message.type, text: message.text, contacts: [], media: null },
  quotedMessage: loaded ? message : undefined,
}))

// `saved` is what the server puts in `text`: English now, Portuguese in older rows.
const placeholders: { name: string; saved: (string | null)[]; fields: Partial<MessageDTO>; shown: Record<Locale, string> }[] = [
  {
    name: 'album', saved: ['Media album', 'Álbum de mídia'],
    fields: { type: 'album', album: { expectedImageCount: 2, expectedVideoCount: 0 } },
    shown: { en: 'Media album', es: 'Álbum multimedia', 'pt-BR': 'Álbum de mídia' },
  },
  {
    name: 'linked device', saved: ['Message unavailable on this linked device', 'Mensagem indisponível neste dispositivo vinculado'],
    fields: { type: 'unavailable', unavailable: { reason: 'linked_device' } },
    shown: { en: 'Message unavailable on this linked device', es: 'Mensaje no disponible en este dispositivo vinculado', 'pt-BR': 'Mensagem indisponível neste dispositivo vinculado' },
  },
  {
    name: 'missing content', saved: ['Message content unavailable', 'Mensagem sem conteúdo disponível'],
    fields: { type: 'unavailable', unavailable: { reason: 'missing_content' } },
    shown: { en: 'Message content unavailable', es: 'Contenido del mensaje no disponible', 'pt-BR': 'Mensagem sem conteúdo disponível' },
  },
  {
    name: 'disappearing on', saved: ['Disappearing messages setting changed', 'Configuração de mensagens temporárias alterada'],
    fields: { type: 'system', system: system({ kind: 'disappearing_mode', duration: 86400 }) },
    shown: { en: 'Disappearing messages setting changed', es: 'Se cambió la configuración de mensajes temporales', 'pt-BR': 'Configuração de mensagens temporárias alterada' },
  },
  {
    name: 'disappearing off', saved: ['Disappearing messages turned off', 'Mensagens temporárias desativadas'],
    fields: { type: 'system', system: system({ kind: 'disappearing_mode', duration: 0 }) },
    shown: { en: 'Disappearing messages turned off', es: 'Mensajes temporales desactivados', 'pt-BR': 'Mensagens temporárias desativadas' },
  },
  {
    name: 'blocked', saved: ['Contact blocked', 'Contato bloqueado'],
    fields: { type: 'system', system: system({ blocked: true }) },
    shown: { en: 'Contact blocked', es: 'Contacto bloqueado', 'pt-BR': 'Contato bloqueado' },
  },
  {
    name: 'unblocked', saved: ['Contact unblocked', 'Contato desbloqueado'],
    fields: { type: 'system', system: system({ blocked: false }) },
    shown: { en: 'Contact unblocked', es: 'Contacto desbloqueado', 'pt-BR': 'Contato desbloqueado' },
  },
  {
    name: 'block changed', saved: ['Block setting changed', 'Configuração de bloqueio alterada'],
    fields: { type: 'system', system: system({}) },
    shown: { en: 'Block setting changed', es: 'Se cambió la configuración de bloqueo', 'pt-BR': 'Configuração de bloqueio alterada' },
  },
  {
    name: 'ended live location', saved: [null], fields: { type: 'location', location },
    shown: { en: 'Live location ended', es: 'Ubicación en tiempo real finalizada', 'pt-BR': 'Localização em tempo real encerrada' },
  },
]

describe.each(['en', 'es', 'pt-BR'] as const)('in %s', (locale) => {
  test.each(placeholders)('$name comes from the fields, not from the saved text', ({ saved, fields, shown }) => {
    activateLocale(locale, bundles[locale])
    for (const text of saved) {
      const message = mockMessage(700, conversationId, { ...fields, text })
      const views = [row(message), quote(message, true), replying(message)]
      // An album has no bubble of its own.
      if (message.type !== 'album') views.push(bubble(message))
      for (const html of views) {
        expect(html).toContain(shown[locale])
        if (text && text !== shown[locale]) expect(html).not.toContain(text)
      }
      expect(messageText(message, i18n.getFixedT(locale, 'message'))).toBe(shown[locale])
    }
  })

  test('a quote that is not loaded names the type instead of the saved text', () => {
    activateLocale(locale, bundles[locale])
    const names = { en: 'Message unavailable', es: 'Mensaje no disponible', 'pt-BR': 'Mensagem indisponível' }
    const html = quote(mockMessage(701, conversationId, { type: 'unavailable', text: 'Saved placeholder' }), false)
    expect(html).toContain(names[locale])
    expect(html).not.toContain('Saved placeholder')
  })

  test('an invite and buttons without their own text get a default', () => {
    activateLocale(locale, bundles[locale])
    const { invite, button, type } = bundles[locale].catalog.message
    const message = mockMessage(702, conversationId, {
      type: 'group_invite', text: null,
      groupInvite: { groupJid: null, name: null, expiresAt: null, url: null, thumbnail: null },
    })
    expect(bubble(message)).toContain(`>${invite.defaultName}<`)
    expect(bubble(message)).toContain(invite.description)
    for (const html of [row(message), quote(message, true), quote(message, false)]) expect(html).toContain(type.group_invite)

    const html = bubble(mockMessage(703, conversationId, {
      interactive: {
        title: null, footer: null, list: { buttonText: null, sections: [] },
        buttons: [
          { kind: 'url', text: null, id: null, url: 'https://example.com/' },
          { kind: 'unsupported', text: null, id: null, url: null },
          { kind: 'reply', text: null, id: 'r', url: null },
        ],
      },
    }))
    expect(html).toContain(button.openLink)
    expect(html).toContain(button.options)
    // A reply without a label has nothing to send, so it is not offered.
    expect(html.match(new RegExp(`<button[^>]*disabled=""[^>]*>(?:<svg.*?</svg>)?${button.unsupported}`, 'g'))).toHaveLength(2)
  })
})

test('text that the sender wrote stays as it is in every language', () => {
  activateLocale('en', en)
  const invite = mockMessage(704, conversationId, {
    type: 'group_invite', text: 'Convite para grupo',
    groupInvite: { groupJid: null, name: 'Grupo do WhatsApp', expiresAt: null, url: null, thumbnail: null },
  })
  expect(bubble(invite)).toContain('>Grupo do WhatsApp<')
  for (const html of [bubble(invite), row(invite), quote(invite, true), quote(invite, false)]) expect(html).toContain('Convite para grupo')
  const html = bubble(mockMessage(705, conversationId, {
    interactive: {
      title: null, footer: null, list: { buttonText: 'Ver opções', sections: [] },
      buttons: [{ kind: 'unsupported', text: 'Copiar código', id: null, url: null }, { kind: 'reply', text: 'Sim', id: 'y', url: null }],
    },
  }))
  for (const text of ['Ver opções', 'Copiar código', 'Sim']) expect(html).toContain(text)
  expect(html).not.toContain('Unsupported action')
  const shared = mockMessage(706, conversationId, { type: 'location', text: null, location: { ...location, ended: false } })
  expect(bubble(shared)).not.toContain('Live location ended')
  expect(row(shared)).toContain('>Location<')
})
