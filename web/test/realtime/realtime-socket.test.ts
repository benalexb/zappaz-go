import { afterEach, describe, expect, test } from 'bun:test'
import { io, type Socket } from '../../src/lib/realtime-socket.ts'

class FakeSocket {
  static instances: FakeSocket[] = []
  static CONNECTING = 0
  static OPEN = 1
  static CLOSING = 2
  static CLOSED = 3
  readonly url: string
  readonly sent: string[] = []
  readyState = FakeSocket.OPEN
  onmessage: ((event: { data: string }) => void) | null = null
  onclose: ((event: { code: number }) => void) | null = null
  onerror: (() => void) | null = null

  constructor(url: string) {
    this.url = url
    FakeSocket.instances.push(this)
  }

  send(data: string) {
    this.sent.push(data)
  }

  close(code = 1000) {
    this.readyState = FakeSocket.CLOSED
    this.onclose?.({ code })
  }

  deliver(frame: unknown) {
    this.onmessage?.({ data: JSON.stringify(frame) })
  }

  deliverRaw(data: string) {
    this.onmessage?.({ data })
  }
}

const Original = globalThis.WebSocket
const originalRandom = Math.random
const originalTimeout = globalThis.setTimeout
const originalClear = globalThis.clearTimeout
const originalQueue = globalThis.queueMicrotask

afterEach(() => {
  globalThis.WebSocket = Original
  Math.random = originalRandom
  globalThis.setTimeout = originalTimeout
  globalThis.clearTimeout = originalClear
  globalThis.queueMicrotask = originalQueue
  FakeSocket.instances = []
})

function install() {
  globalThis.WebSocket = FakeSocket as unknown as typeof WebSocket
  FakeSocket.instances = []
}

function timers() {
  const pending: Array<{ delay: number; fn: () => void; id: number }> = []
  let next = 1
  globalThis.setTimeout = ((fn: () => void, delay?: number) => {
    const id = next
    next += 1
    const entry = {
      delay: delay ?? 0,
      id,
      fn: () => {
        const index = pending.findIndex((item) => item.id === id)
        if (index >= 0) pending.splice(index, 1)
        fn()
      },
    }
    pending.push(entry)
    return id as unknown as ReturnType<typeof setTimeout>
  }) as typeof setTimeout
  globalThis.clearTimeout = ((id?: ReturnType<typeof setTimeout>) => {
    const index = pending.findIndex((item) => item.id === (id as unknown as number))
    if (index >= 0) pending.splice(index, 1)
  }) as typeof clearTimeout
  return pending
}

function latest() {
  const socket = FakeSocket.instances.at(-1)
  if (!socket) throw new Error('missing socket')
  return socket
}

function open(socket: Socket, id = 'socket-id-20-chars') {
  latest().deliver({ t: 'open', id })
  expect(socket.connected).toBe(true)
  expect(socket.id).toBe(id)
}

describe('realtime socket', () => {
  test('defaults autoConnect and ignores transports', () => {
    install()
    const socket = io('https://app.example/ignored', { path: '/api/ws', transports: ['websocket'], withCredentials: true })
    expect(latest().url).toBe('wss://app.example/api/ws')
    const count = FakeSocket.instances.length
    socket.connect()
    expect(FakeSocket.instances.length).toBe(count)
  })

  test('connect is a no-op while an attempt is open', () => {
    install()
    const socket = io('http://localhost', { path: '/api/ws', autoConnect: false })
    socket.connect()
    socket.connect()
    expect(FakeSocket.instances).toHaveLength(1)
  })

  test('flushes buffered emits before the connect listener', () => {
    install()
    const socket = io('http://localhost', { path: '/api/ws', autoConnect: false })
    const order: string[] = []
    socket.emit('chat.session.subscribe', { sessionId: 's' }, () => order.push('ack'))
    socket.on('connect', () => order.push('connect'))
    socket.connect()
    open(socket)
    expect(order).toEqual(['connect'])
    expect(JSON.parse(latest().sent[0] ?? '{}')).toMatchObject({
      t: 'emit',
      event: 'chat.session.subscribe',
      data: { sessionId: 's' },
    })
  })

  test('acks, reserved names, malformed frames, and a timeout racing a late ack', () => {
    install()
    const pending = timers()
    const debug: unknown[] = []
    const original = console.debug
    console.debug = (...args: unknown[]) => debug.push(args)
    const socket = io('http://localhost', { path: '/api/ws', autoConnect: false })
    socket.connect()
    open(socket)
    const seen: unknown[] = []
    socket.on('app.invalidate', (data) => seen.push(data))
    socket.on('connect', () => seen.push('reserved'))
    latest().deliver({ t: 'event', event: 'app.invalidate', data: { version: 1 } })
    latest().deliver({ t: 'event', event: 'connect', data: { no: true } })
    latest().deliver({ t: 'nope' })
    latest().deliverRaw('not-json')
    expect(seen).toEqual([{ version: 1 }])

    let acked: unknown
    socket.emit('logs.subscribe', { sessionId: 's' }, (data) => {
      acked = data
    })
    const sent = JSON.parse(latest().sent.at(-1) ?? '{}')
    latest().deliver({ t: 'ack', ack: sent.ack, data: { ok: true } })
    expect(acked).toEqual({ ok: true })
    latest().deliver({ t: 'ack', ack: 999, data: { ok: false } })

    const results: Array<Error | null> = []
    socket.timeout(25).emit('chat.session.subscribe', { sessionId: 's' }, (error) => results.push(error))
    const ackId = JSON.parse(latest().sent.at(-1) ?? '{}').ack
    pending.find((item) => item.delay === 25)?.fn()
    latest().deliver({ t: 'ack', ack: ackId, data: { ok: true } })
    expect(results).toHaveLength(1)
    expect(results[0]?.message).toBe('operation has timed out')
    console.debug = original
  })

  test('emitWithAck resolves and a ping replies pong', async () => {
    install()
    const socket = io('http://localhost', { path: '/api/ws', autoConnect: false })
    socket.connect()
    open(socket)
    const pending = socket.timeout(1000).emitWithAck('logs.subscribe', { sessionId: 's' })
    const ackId = JSON.parse(latest().sent.at(-1) ?? '{}').ack
    latest().deliver({ t: 'ack', ack: ackId, data: { ok: true } })
    await expect(pending).resolves.toEqual({ ok: true })
    latest().deliver({ t: 'ping' })
    expect(JSON.parse(latest().sent.at(-1) ?? '{}')).toEqual({ t: 'pong' })
  })

  test('reconnect jitter, and no reconnect after 4000, connect_error, or disconnect', () => {
    install()
    Math.random = () => 0
    const pending = timers()
    const socket = io('http://localhost', { path: '/api/ws', autoConnect: false })
    const attempts: number[] = []
    const errors: string[] = []
    const reasons: string[] = []
    socket.io.on('reconnect_attempt', (attempt) => attempts.push(attempt as number))
    socket.on('connect_error', (error) => errors.push((error as Error).message))
    socket.on('disconnect', (reason) => reasons.push(reason as string))
    socket.connect()
    latest().close(1006)
    expect(errors).toEqual(['websocket error'])
    const fresh = () => {
      const known = new Set(pending)
      return () => pending.filter((item) => !known.has(item))
    }
    expect(pending.map((item) => item.delay)).toContain(500)
    pending.find((item) => item.delay === 500)?.fn()
    expect(attempts).toEqual([1])
    latest().close(1006)
    expect(pending.map((item) => item.delay)).toContain(1000)
    pending.find((item) => item.delay === 1000)?.fn()
    latest().close(1006)
    pending.find((item) => item.delay === 2000)?.fn()
    latest().close(1006)
    expect(pending.map((item) => item.delay)).toContain(2500)
    pending.find((item) => item.delay === 2500)?.fn()
    expect(attempts).toEqual([1, 2, 3, 4])
    open(socket)

    Math.random = () => 1
    const afterOpen = fresh()
    latest().close(1001)
    expect(reasons).toEqual(['transport close'])
    expect(afterOpen().map((item) => item.delay)).toEqual([1500])
    afterOpen()[0]?.fn()
    open(socket)

    const after4000 = fresh()
    latest().close(4000)
    expect(reasons.at(-1)).toBe('io server disconnect')
    expect(after4000().filter((item) => item.delay < 25_000)).toEqual([])

    socket.connect()
    const frameErrors: Array<Error & { data?: { code?: string } }> = []
    socket.on('connect_error', (error) => frameErrors.push(error as Error & { data?: { code?: string } }))
    const afterDenied = fresh()
    latest().deliver({ t: 'connect_error', data: { code: 'UNAUTHORIZED', message: 'Access denied' } })
    latest().close(4401)
    expect(frameErrors.map((error) => error.message)).toEqual(['Access denied'])
    expect(frameErrors[0]?.data?.code).toBe('UNAUTHORIZED')
    expect(afterDenied().filter((item) => item.delay < 25_000)).toEqual([])

    socket.connect()
    open(socket)
    const afterDisconnect = fresh()
    socket.disconnect()
    expect(reasons).toContain('io client disconnect')
    expect(socket.connected).toBe(false)
    expect(socket.id).toBeUndefined()
    expect(afterDisconnect().filter((item) => item.delay < 25_000)).toEqual([])
  })

  test('close 4408 is a ping timeout and reconnects once', () => {
    install()
    Math.random = () => 0
    const pending = timers()
    const socket = io('http://localhost', { path: '/api/ws', autoConnect: false })
    const reasons: string[] = []
    const errors: string[] = []
    socket.on('disconnect', (reason) => reasons.push(reason as string))
    socket.on('connect_error', (error) => errors.push((error as Error).message))
    socket.connect()
    latest().onerror?.()
    latest().close(1006)
    expect(errors).toEqual(['websocket error'])
    expect(pending.filter((item) => item.delay === 500)).toHaveLength(1)
    pending.find((item) => item.delay === 500)?.fn()
    open(socket)
    latest().close(4408)
    expect(reasons).toEqual(['ping timeout'])
    expect(pending.filter((item) => item.delay === 500)).toHaveLength(1)
  })

  test('a missed heartbeat is a ping timeout and listener errors stay isolated', () => {
    install()
    const pending = timers()
    const thrown: unknown[] = []
    globalThis.queueMicrotask = (fn) => {
      try {
        fn()
      } catch (error) {
        thrown.push(error)
      }
    }
    Math.random = () => 0
    const seen: number[] = []
    const socket = io('http://localhost', { path: '/api/ws', autoConnect: false })
    const manager = socket.io
    manager.on('reconnect_attempt', () => seen.push(2))
    socket.connect()
    open(socket)
    const reasons: string[] = []
    socket.on('disconnect', (reason) => reasons.push(reason as string))
    socket.on('app.invalidate', () => {
      throw new Error('listener failed')
    })
    socket.on('app.invalidate', () => seen.push(1))
    latest().deliver({ t: 'event', event: 'app.invalidate', data: {} })
    expect(seen).toEqual([1])
    expect(thrown).toHaveLength(1)
    pending.find((item) => item.delay === 25_000)?.fn()
    expect(reasons).toEqual(['ping timeout'])
    socket.removeAllListeners()
    pending.find((item) => item.delay === 500)?.fn()
    expect(seen).toContain(2)
    expect(socket.io).toBe(manager)
  })

  test('disconnect rejects a timed ack and drops a plain one', () => {
    install()
    const socket = io('http://localhost', { path: '/api/ws', autoConnect: false })
    socket.connect()
    open(socket)
    const plain: unknown[] = []
    const timed: Array<Error | null> = []
    socket.emit('logs.subscribe', { sessionId: 's' }, (data) => plain.push(data))
    socket.timeout(1000).emit('chat.session.subscribe', { sessionId: 's' }, (error) => timed.push(error))
    socket.disconnect()
    expect(plain).toEqual([])
    expect(timed).toHaveLength(1)
    expect(timed[0]?.message).toBe('socket has been disconnected')
    expect(socket.connected).toBe(false)
  })
})
