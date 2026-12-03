// Native WebSocket client with the slice of the socket.io-client v4 API the UI uses.
// socket.io-client listeners are untyped; narrower callbacks must stay assignable.
// biome-ignore lint/suspicious/noExplicitAny: public listener signature matches socket.io-client
type Listener = (...args: any[]) => void

export interface SocketOptions {
  path?: string
  transports?: string[]
  withCredentials?: boolean
  autoConnect?: boolean
}

interface AckRecord {
  success: (data: unknown) => void
  fail?: (error: Error) => void
}

interface BufferedEmit {
  event: string
  data: unknown
  ack?: number
  fail?: (error: Error) => void
}

const reserved = new Set(['connect', 'connect_error', 'disconnect'])

export class Manager {
  private listeners = new Map<string, Set<Listener>>()

  on(event: string, fn: Listener): this {
    const set = this.listeners.get(event) ?? new Set()
    set.add(fn)
    this.listeners.set(event, set)
    return this
  }

  off(event: string, fn: Listener): this {
    this.listeners.get(event)?.delete(fn)
    return this
  }

  emit(event: string, ...args: unknown[]): void {
    for (const fn of this.listeners.get(event) ?? []) callListener(fn, args)
  }
}

export class Socket {
  id: string | undefined
  connected = false
  readonly io = new Manager()

  private readonly target: string
  private ws: WebSocket | undefined
  private connecting = false
  private opened = false
  private closedByClient = false
  private sawConnectError = false
  private openingFailed = false
  private missedHeartbeat = false
  private closeHandled = false
  private attempt = 0
  private nextAck = 0
  private reconnectTimer: ReturnType<typeof setTimeout> | undefined
  private heartbeat: ReturnType<typeof setTimeout> | undefined
  private readonly buffer: BufferedEmit[] = []
  private readonly acks = new Map<number, AckRecord>()
  private readonly listeners = new Map<string, Set<Listener>>()

  constructor(url: string, options?: SocketOptions) {
    const path = options?.path ?? '/socket.io'
    const suffix = path.startsWith('/') ? path : `/${path}`
    const parsed = new URL(url)
    const protocol = parsed.protocol === 'https:' ? 'wss:' : 'ws:'
    this.target = `${protocol}//${parsed.host}${suffix}`
    if (options?.autoConnect !== false) this.connect()
  }

  connect(): this {
    if (this.connected || this.connecting) return this
    this.closedByClient = false
    this.sawConnectError = false
    this.openingFailed = false
    this.missedHeartbeat = false
    this.closeHandled = false
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer)
      this.reconnectTimer = undefined
    }
    this.connecting = true
    const ws = new WebSocket(this.target)
    this.ws = ws
    ws.onmessage = (event) => {
      if (this.ws !== ws) return
      this.onFrame(event.data)
    }
    ws.onerror = () => {
      if (this.ws !== ws || this.closeHandled || this.opened) return
      this.failOpening()
    }
    ws.onclose = (event) => {
      if (this.ws !== ws || this.closeHandled) return
      this.closeHandled = true
      this.onClose(event.code)
    }
    return this
  }

  disconnect(): this {
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer)
      this.reconnectTimer = undefined
    }
    const error = new Error('socket has been disconnected')
    for (const item of this.buffer) item.fail?.(error)
    this.buffer.length = 0
    for (const record of this.acks.values()) record.fail?.(error)
    this.acks.clear()
    this.closedByClient = true
    const ws = this.ws
    if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING))
      ws.close(1000)
    else if (this.connected || this.opened) this.finishClose('io client disconnect')
    return this
  }

  on(event: string, fn: Listener): this {
    const set = this.listeners.get(event) ?? new Set()
    set.add(fn)
    this.listeners.set(event, set)
    return this
  }

  off(event: string, fn?: Listener): this {
    if (!fn) this.listeners.delete(event)
    else this.listeners.get(event)?.delete(fn)
    return this
  }

  removeAllListeners(event?: string): this {
    if (event) this.listeners.delete(event)
    else this.listeners.clear()
    return this
  }

  emit(event: string, data: unknown, ack?: (response: unknown) => void): this {
    this.enqueue(event, data, ack)
    return this
  }

  timeout(ms: number): {
    emit: (
      event: string,
      data: unknown,
      ack: (err: Error | null, response?: unknown) => void,
    ) => void
    emitWithAck: (event: string, data: unknown) => Promise<unknown>
  } {
    return {
      emit: (event, data, ack) => {
        let settled = false
        const timer = setTimeout(() => {
          if (settled) return
          settled = true
          ack(new Error('operation has timed out'))
        }, ms)
        this.enqueue(
          event,
          data,
          (response) => {
            if (settled) return
            settled = true
            clearTimeout(timer)
            ack(null, response)
          },
          (error) => {
            if (settled) return
            settled = true
            clearTimeout(timer)
            ack(error)
          },
        )
      },
      emitWithAck: (event, data) =>
        new Promise((resolve, reject) => {
          this.timeout(ms).emit(event, data, (error, response) => {
            if (error) reject(error)
            else resolve(response)
          })
        }),
    }
  }

  private enqueue(
    event: string,
    data: unknown,
    ack?: (response: unknown) => void,
    fail?: (error: Error) => void,
  ): void {
    let id: number | undefined
    if (ack) {
      this.nextAck += 1
      id = this.nextAck
      this.acks.set(id, { success: ack, fail })
    }
    if (!this.connected) {
      this.buffer.push({ event, data, ack: id, fail })
      return
    }
    this.sendEmit(event, data, id)
  }

  private sendEmit(event: string, data: unknown, ack?: number): void {
    const frame: { t: 'emit'; event: string; data: unknown; ack?: number } = {
      t: 'emit',
      event,
      data,
    }
    if (ack !== undefined) frame.ack = ack
    this.ws?.send(JSON.stringify(frame))
  }

  private flush(): void {
    const pending = this.buffer.splice(0)
    for (const item of pending) this.sendEmit(item.event, item.data, item.ack)
  }

  private onFrame(raw: unknown): void {
    let frame: { t?: string; id?: string; event?: string; data?: unknown; ack?: number }
    try {
      frame = typeof raw === 'string' ? JSON.parse(raw) : {}
    } catch {
      this.debug('ignored malformed frame')
      return
    }
    if (frame.t === 'open' && typeof frame.id === 'string') {
      if (this.reconnectTimer) {
        clearTimeout(this.reconnectTimer)
        this.reconnectTimer = undefined
      }
      this.id = frame.id
      this.connected = true
      this.connecting = false
      this.opened = true
      this.attempt = 0
      this.flush()
      this.armHeartbeat()
      this.emitLocal('connect')
      return
    }
    if (frame.t === 'connect_error') {
      this.sawConnectError = true
      this.connecting = false
      const data = frame.data as { message?: string } | undefined
      const error = Object.assign(new Error(data?.message ?? 'connect_error'), { data })
      this.emitLocal('connect_error', error)
      return
    }
    if (frame.t === 'ping') {
      this.ws?.send(JSON.stringify({ t: 'pong' }))
      this.armHeartbeat()
      return
    }
    if (frame.t === 'ack') {
      const record = frame.ack === undefined ? undefined : this.acks.get(frame.ack)
      if (record && frame.ack !== undefined) {
        this.acks.delete(frame.ack)
        record.success(frame.data)
      }
      return
    }
    if (frame.t === 'event' && typeof frame.event === 'string') {
      if (reserved.has(frame.event)) return
      this.emitLocal(frame.event, frame.data)
      return
    }
    this.debug('ignored frame')
  }

  private onClose(code: number): void {
    if (!this.opened) {
      this.failOpening()
      return
    }
    let reason = 'transport close'
    let reconnect = !this.closedByClient
    if (this.closedByClient) reason = 'io client disconnect'
    else if (code === 4000) {
      reason = 'io server disconnect'
      reconnect = false
    } else if (code === 4408 || this.missedHeartbeat) reason = 'ping timeout'
    this.finishClose(reason, reconnect)
  }

  private failOpening(): void {
    this.connecting = false
    if (this.closedByClient || this.sawConnectError || this.openingFailed || this.opened) return
    this.openingFailed = true
    this.emitLocal('connect_error', new Error('websocket error'))
    this.scheduleReconnect()
  }

  private finishClose(reason: string, reconnect = false): void {
    if (!this.opened && !this.connected) return
    this.connected = false
    this.opened = false
    this.connecting = false
    this.id = undefined
    if (this.heartbeat) clearTimeout(this.heartbeat)
    const error = new Error('socket has been disconnected')
    for (const record of this.acks.values()) record.fail?.(error)
    this.acks.clear()
    for (const item of this.buffer) item.fail?.(error)
    this.buffer.length = 0
    this.emitLocal('disconnect', reason)
    if (reconnect) this.scheduleReconnect()
  }

  private scheduleReconnect(): void {
    if (this.closedByClient || this.reconnectTimer) return
    this.attempt += 1
    const n = this.attempt
    const base = Math.min(1000 * 2 ** (n - 1), 5000)
    const delay = base * (1 + (Math.random() * 2 - 1) * 0.5)
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = undefined
      this.io.emit('reconnect_attempt', n)
      this.connect()
    }, delay)
  }

  private armHeartbeat(): void {
    if (this.heartbeat) clearTimeout(this.heartbeat)
    this.heartbeat = setTimeout(() => {
      this.missedHeartbeat = true
      this.ws?.close()
    }, 25_000)
  }

  private emitLocal(event: string, ...args: unknown[]): void {
    for (const fn of this.listeners.get(event) ?? []) callListener(fn, args)
  }

  private debug(message: string): void {
    if (import.meta.env?.DEV) console.debug(message)
  }
}

export function io(url: string, options?: SocketOptions): Socket {
  return new Socket(url, options)
}

function callListener(fn: Listener, args: unknown[]): void {
  try {
    fn(...args)
  } catch (error) {
    queueMicrotask(() => {
      throw error
    })
  }
}
