import { expect, test } from 'bun:test'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import MessageHistory from '../../src/components/chat/message-history.tsx'
import type { ChatMessage } from '../../src/lib/chat/types.ts'
import { mockMessage } from './mock-data.ts'

const conversationId = '22222222-2222-4222-8222-222222222222'

// The server stores '' for the ID of a quote that PostgreSQL refuses. A message that is being sent has that ID too.
test('a quote without an ID does not show the message that is being sent', () => {
  const reply = mockMessage(1, conversationId, {
    text: 'reply', replyTo: { messageRecordId: null, messageId: '', senderJid: null, type: 'text', text: 'what was quoted', contacts: [], media: null },
  })
  const unsent: ChatMessage = { ...mockMessage(2, conversationId, { fromMe: true, text: 'my unsent text', messageId: '' }), localStatus: 'failed' }
  const html = renderToStaticMarkup(createElement(MessageHistory, { conversationId, displayName: 'Contato', messages: [reply, unsent] }))
  expect(html).toContain('what was quoted')
  expect(html.split('my unsent text')).toHaveLength(2)
})
