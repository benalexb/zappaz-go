import { rm } from 'node:fs/promises'
import { join } from 'node:path'
import { chrome, devToolsPort } from './chrome'
import { tempDir } from './tmp'

type Reply = { result?: { value?: unknown }; exceptionDetails?: { text: string; exception?: { description?: string } } }

/** Headless Chrome with one page, driven over the DevTools protocol. */
export async function openBrowser() {
  if (!chrome) throw new Error('Chrome is required')
  const profile = await tempDir('browser')
  const browser = Bun.spawn([chrome, '--headless', '--no-sandbox', '--disable-gpu', '--disable-background-networking', '--no-proxy-server', '--remote-debugging-port=0', `--user-data-dir=${join(profile, 'chrome')}`, 'about:blank'], { stdout: 'ignore', stderr: 'ignore' })
  const stop = async () => {
    browser.kill()
    await browser.exited
    await rm(profile, { recursive: true, force: true })
  }
  try {
    const port = await devToolsPort(join(profile, 'chrome'))
    const pages = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json() as { type: string; webSocketDebuggerUrl: string }[]
    const page = pages.find((item) => item.type === 'page')
    if (!page) throw new Error('Chrome page unavailable')
    const socket = new WebSocket(page.webSocketDebuggerUrl)
    await new Promise<void>((resolve, reject) => {
      socket.addEventListener('open', () => resolve(), { once: true })
      socket.addEventListener('error', () => reject(new Error('Chrome connection failed')), { once: true })
    })
    const pending = new Map<number, { resolve: (value: Reply) => void; reject: (reason: Error) => void }>()
    let id = 0
    socket.addEventListener('message', (event) => {
      const message = JSON.parse(String(event.data)) as { id?: number; result?: Reply; error?: { message: string } }
      if (!message.id) return
      const callback = pending.get(message.id)
      pending.delete(message.id)
      if (message.error) callback?.reject(new Error(message.error.message))
      else callback?.resolve(message.result ?? {})
    })
    const command = (method: string, params: Record<string, unknown> = {}) => new Promise<Reply>((resolve, reject) => {
      const request = ++id
      const timeout = setTimeout(() => { pending.delete(request); reject(new Error(`Timed out: ${method}`)) }, 15000)
      pending.set(request, {
        resolve: (value) => { clearTimeout(timeout); resolve(value) },
        reject: (error) => { clearTimeout(timeout); reject(error) },
      })
      socket.send(JSON.stringify({ id: request, method, params }))
    })
    const evaluate = async <T>(expression: string) => {
      const reply = await command('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true, userGesture: true })
      if (reply.exceptionDetails) throw new Error(reply.exceptionDetails.exception?.description ?? reply.exceptionDetails.text)
      return reply.result?.value as T
    }
    /** Waits until the expression is truthy. A navigation in between only delays it. */
    const until = async (expression: string) => {
      let last: unknown
      for (let attempt = 0; attempt < 200; attempt++) {
        last = await evaluate(expression).catch((error: Error) => error.message)
        if (last && typeof last !== 'string') return
        if (typeof last === 'string' && last !== '' && !/context|navigated/i.test(last)) throw new Error(`${expression}: ${last}`)
        await Bun.sleep(25)
      }
      throw new Error(`Timed out: ${expression}\n${await evaluate('document.body?.innerText')}`)
    }
    return { command, evaluate, until, close: async () => { socket.close(); await stop() } }
  } catch (error) {
    await stop()
    throw error
  }
}
