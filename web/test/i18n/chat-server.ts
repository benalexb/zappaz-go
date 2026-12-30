import { mockConversations, mockMessage, mockSessionId } from '../chat/mock-data'
import { appFile, appUser } from '../support/app'

const label = { id: '00000000-0000-4000-8000-000000000901', sessionId: mockSessionId, name: 'VIP', description: '', color: '#14b8a6' }
const sessions = [{ id: mockSessionId, displayName: 'Loja', status: 'open', jid: '5511900000100@s.whatsapp.net', profilePictureUrl: '', enabled: true, archived: false, userId: appUser.id, config: { signatureEnabled: false, signatureName: '', messageOnCall: '', rejectCalls: false, ignoreGroups: false, markOnlineOnConnect: false, syncFullHistory: false } }]

/** Two days before `now` for the first message of the first conversation, and today for the others. */
function conversations(now: Date) {
  const today = now.toISOString()
  const before = new Date(now.getTime() - 2 * 86_400_000).toISOString()
  return mockConversations.map((conversation, index) => {
    const extra = index ? [] : [
      mockMessage(220, conversation.id, { fromMe: true, status: 'read', text: 'Editado', editedAt: today }),
      mockMessage(221, conversation.id, { type: 'poll', text: null, poll: { name: 'Quando?', selectableOptionsCount: 1, options: [{ name: 'Segunda', hash: 'a', votes: 1 }, { name: 'Sexta', hash: 'b', votes: 0 }], votes: [{ voterId: 'x', fromMe: false, selectedOptions: ['a'], timestamp: null }] } }),
      mockMessage(222, conversation.id, { type: 'text', text: 'Pedido', interactive: { title: null, footer: null, buttons: [], payment: { referenceId: 'A1', currency: 'BRL', totalAmount: { value: 123_456, offset: 100 }, items: [{ name: 'Camisa', quantity: 2 }], pixCode: '000201' } } }),
      mockMessage(223, conversation.id, { type: 'text', text: 'Escolha', interactive: { title: null, footer: null, buttons: [], list: { buttonText: 'Ver', sections: [{ title: null, rows: [{ id: '1', title: 'Um', description: null }] }] } } }),
      mockMessage(224, conversation.id, { type: 'text', text: 'https://youtu.be/dQw4w9WgXcQ' }),
    ]
    const messages = [...conversation.messages, ...extra].map((message, position) => ({ ...message, orderAt: index === 0 && position === 0 ? before : new Date(now.getTime() + position).toISOString() }))
    return { ...conversation, labelIds: index ? [] : [label.id], contact: conversation.contact && { ...conversation.contact, isSaved: index < 3 }, lastMessage: messages.at(-1) ?? null, lastActivityAt: messages.length ? today : null, messages }
  })
}

const list = (data: unknown[]) => ({ status: 'success', data, page: { hasMore: false, nextCursor: null } })
const one = (data: unknown) => ({ status: 'success', data })

/** The built app with one session and its chats, so a test can use the chat page as a person does. It refuses the `broken` files, never answers for the `stuck` ones, and puts `workerStart` before the code of the PDF.js worker. */
export function serveChat(output: string, { broken, stuck, workerStart }: { broken?: RegExp; stuck?: RegExp; workerStart?: string } = {}) {
  const chats = conversations(new Date())
  let translation = { translateIncoming: false, readingLanguage: null as string | null, translateOutgoing: false, writingLanguage: null as string | null, hasOriginals: false, hasTranscripts: false }
  const typed = new Map<string, string>()
  const transcripts = new Map<string, string>()
  const media = chats[0].messages.flatMap((message) => message.media ? [{ ...message.media, message }] : [])
  function api(path: string, params: URLSearchParams, method: string, body: any): unknown {
    if (path === '/api/auth/get-session') return { session: {}, user: appUser }
    if (path === '/api/v1/session') return { data: sessions, total: 1 }
    if (path === '/api/v1/media/limits') return one({ maxFileSizeBytes: 1_048_576, maxFileSizeMb: 1 })
    if (path === '/api/ai/connections') return one([{ id: 'a1', provider: 'openai', baseUrl: null, keyHint: '1234', model: 'gpt-6-luna', translates: true, transcriptionModel: 'gpt-transcribe', transcribes: true, needsKey: false }])
    if (path.startsWith('/api/ai/session/')) {
      if (path.endsWith('/settings')) {
        translation = { ...translation, ...body }
        return one(translation)
      }
      const [, chatId, messageId] = path.match(/conversations\/([^/]+)\/originals(?:\/(.+))?$/) ?? []
      if (chatId) {
        const sent = chats.find((chat) => chat.id === chatId)?.messages ?? []
        if (messageId) {
          translation.hasOriginals = true
          typed.set(messageId, body.text)
        }
        const originals = [...typed].map(([id, text]) => ({ messageId: id, sent: sent.find((message) => message.id === id)?.text, text }))
        return one(messageId ? originals.find((item) => item.messageId === messageId) : originals.filter((item) => body.messageIds.includes(item.messageId)))
      }
      const [, voiceId] = path.match(/\/transcripts(?:\/(.+))?$/) ?? []
      if (voiceId) {
        translation.hasTranscripts = true
        transcripts.set(voiceId, 'Olá de viva voz')
        return one({ messageId: voiceId, text: transcripts.get(voiceId) })
      }
      if (path.endsWith('/transcripts')) return one([...transcripts].map(([messageId, text]) => ({ messageId, text })).filter((item) => body.messageIds.includes(item.messageId)))
      if (path.endsWith('/suggested-language')) return one({ language: 'fr' })
      if (path.endsWith('/draft')) return one({ text: `[${body.language}] ${body.text}` })
      const asked = chats.flatMap((chat) => chat.messages).filter((message) => body.messageIds.includes(message.id)).map(({ id, text }) => ({ id, text: transcripts.get(id) ?? text }))
      // The last one fails, so the page shows that too.
      return one({
        translations: asked.slice(0, -1).map(({ id, text }) => ({ messageId: id, source: text, text: `[${body.language}] ${text}` })),
        failures: asked.slice(-1).map(({ id }) => ({ messageId: id, code: 'AI_RATE_LIMITED' })),
      })
    }
    const [, section, id, part] = path.replace(`/api/v1/session/${mockSessionId}`, '').split('/')
    if (section === 'conversation-labels') return one([label])
    if (section === 'quick-messages') return one([])
    if (section === 'contacts') return list(chats.flatMap((chat) => chat.contact ?? []))
    if (section === 'library') {
      const entries = params.get('kind') === 'media' || params.get('kind') === 'all' ? media : media.filter((item) => item.kind === params.get('kind'))
      const { id: chatId, sessionId, displayName, avatarUrl, isGroup } = chats[0]
      return { ...list(entries.map(({ message }) => ({ message, conversation: { id: chatId, sessionId, displayName, avatarUrl, isGroup } }))), count: entries.length }
    }
    if (section !== 'conversations') return undefined
    if (!id) return list(chats.map(({ messages: _, ...chat }) => chat))
    const chat = chats.find((item) => item.id === id)
    if (!chat) return undefined
    const { messages, ...conversation } = chat
    if (part === 'messages' && method === 'POST') {
      const at = new Date().toISOString()
      const message = { ...mockMessage(300 + messages.length, chat.id, { fromMe: true, status: 'sent', text: body.text, clientRequestId: body.clientRequestId }), orderAt: at }
      messages.push(message)
      return one(message)
    }
    if (part === 'messages' && method === 'GET') return { ...list(messages), boundaries: { first: null, last: null } }
    if (part === 'media') return { ...list(chat === chats[0] ? media : []), count: chat === chats[0] ? media.length : 0 }
    return one(conversation)
  }
  return Bun.serve({
    port: 0,
    hostname: '127.0.0.1',
    // Bun would close the `stuck` requests after 10 seconds.
    idleTimeout: 0,
    async fetch(request, server) {
      const { pathname, searchParams } = new URL(request.url)
      if (pathname === '/api/ws') return server.upgrade(request) ? undefined : new Response('websocket only', { status: 400 })
      if (broken?.test(pathname)) return new Response(null, { status: 503 })
      if (stuck?.test(pathname)) return new Promise<Response>(() => {})
      if (workerStart && /\/pdf\.worker/.test(pathname)) return new Response(`${workerStart}\n${await (await appFile(output, pathname)).text()}`, { headers: { 'Content-Type': 'text/javascript' } })
      if (!pathname.startsWith('/api/')) return new Response(await appFile(output, pathname))
      const answer = api(pathname, searchParams, request.method, await request.json().catch(() => null))
      return answer ? Response.json(answer) : new Response('not found', { status: 404 })
    },
    websocket: {
      open(socket) { socket.send(JSON.stringify({ t: 'open', id: 'socket' })) },
      message(socket, raw) {
        const frame = JSON.parse(String(raw)) as { t: string; event?: string; ack?: number }
        if (frame.ack === undefined) return
        const subscribe = frame.event === 'chat.session.subscribe'
        socket.send(JSON.stringify({ t: 'ack', ack: frame.ack, data: subscribe ? { ok: true, data: { sessionId: mockSessionId, subscribed: true } } : { ok: true } }))
        if (subscribe) socket.send(JSON.stringify({ t: 'event', event: 'chat.session.state', data: { version: 1, eventId: crypto.randomUUID(), occurredAt: new Date().toISOString(), sessionId: mockSessionId, data: { sessionId: mockSessionId, connected: true, enabled: true, syncStatus: 'idle' } } }))
      },
    },
  })
}
