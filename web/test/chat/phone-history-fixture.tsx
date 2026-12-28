import '../support/pt-br'
import { useState } from 'react'
import { createRoot } from 'react-dom/client'
import MessageHistory from '../../src/components/chat/message-history'
import { ApiError } from '../../src/lib/api-error'
import { mockMessage } from './mock-data'

const conversation = '00000000-0000-4000-8000-000000000001'
const page = (first: number, count: number) => Array.from({ length: count }, (_, i) => mockMessage(first + i, conversation, { type: 'text', text: `Mensagem ${first + i}` }))
let answer: { resolve: (more: boolean) => void; reject: (error: unknown) => void } | undefined
let prepend: (first: number, count: number) => void = () => {}
let setHasOlder: (value: boolean) => void = () => {}
let append: (id: number) => void = () => {}
let connect: (value: boolean) => void = () => {}
function Fixture() {
  const [messages, setMessages] = useState(page(200, 20))
  const [hasOlder, setOlder] = useState(true)
  const [connected, setConnected] = useState(true)
  prepend = (first, count) => setMessages(current => [...page(first, count), ...current])
  append = id => setMessages(current => [...current, ...page(id, 1)])
  setHasOlder = setOlder
  connect = setConnected
  return <MessageHistory conversationId={conversation} displayName="Contato" messages={messages} hasOlder={hasOlder} onLoadOlder={async () => {}} onAskPhone={connected ? () => new Promise((resolve, reject) => { answer = { resolve, reject } }) : undefined} />
}
const wait = async (predicate: () => boolean, label: string) => { for (let i = 0; i < 100; i++) { if (predicate()) return; await new Promise(resolve => setTimeout(resolve, 20)) } throw new Error(label) }
const frames = () => new Promise<void>(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve())))
const check = (condition: unknown, message: string) => { if (!condition) throw new Error(message) }
const button = (text: string) => Array.from(document.querySelectorAll('button')).find(item => item.textContent === text)
const ask = 'Buscar mensagens anteriores no celular'
async function run() {
  const root = createRoot(document.getElementById('root')!)
  root.render(<Fixture />)
  await wait(() => !!document.querySelector('section'), 'mount')
  const history = document.querySelector('section')!
  const item = (id: number) => Array.from(history.querySelectorAll<HTMLElement>('[data-message-id]')).find(element => element.textContent?.includes(`Mensagem ${id}`))!
  check(!button(ask), 'the stored messages come first')
  setHasOlder(false)
  await wait(() => !!button(ask), 'ask button')
  history.scrollTop = 0
  await frames()
  button(ask)!.click()
  await wait(() => button('Consultando o celular…')?.ariaDisabled === 'true', 'waiting')
  // The user reads on while the phone answers, and the messages arrive before the request ends.
  history.scrollTop = 150
  await frames()
  const top = item(203).getBoundingClientRect().top
  prepend(100, 10)
  await wait(() => !!item(100), 'prepend')
  await frames()
  check(Math.abs(item(203).getBoundingClientRect().top - top) <= 1, 'the messages in view must stay in place')
  answer!.resolve(true)
  await wait(() => button(ask)?.ariaDisabled === 'false', 'more on the phone')
  button(ask)!.click()
  await wait(() => !!button('Consultando o celular…'), 'second request')
  answer!.reject(new ApiError('timeout', 504, { ok: false, error: { code: 'PHONE_NOT_RESPONDING', message: 'x' } }))
  await wait(() => button(ask)?.ariaDisabled === 'false', 'a failure can be tried again')
  // A request that brings nothing leaves the user at the end, where new messages stay in view.
  history.scrollTop = history.scrollHeight
  await frames()
  button(ask)!.click()
  await wait(() => !!button('Consultando o celular…'), 'request from the end')
  append(299)
  await wait(() => !!item(299), 'new message during the wait')
  await frames()
  check(history.scrollHeight - history.scrollTop - history.clientHeight < 80, 'new messages must stay in view during the wait')
  answer!.reject(new Error('offline'))
  await wait(() => button(ask)?.ariaDisabled === 'false', 'ready after the request from the end')
  append(300)
  await wait(() => !!item(300), 'new message')
  await frames()
  check(history.scrollHeight - history.scrollTop - history.clientHeight < 80, 'new messages must stay in view')
  connect(false)
  await wait(() => !button(ask), 'not while disconnected')
  connect(true)
  await wait(() => !!button(ask), 'connected again')
  button(ask)!.click()
  await wait(() => !!button('Consultando o celular…'), 'third request')
  answer!.resolve(false)
  await wait(() => !button(ask) && !!history.textContent?.includes('não tem mensagens anteriores'), 'end of the history')
  root.unmount(); document.body.textContent = 'ok'
}
run().catch(error => { document.body.textContent = `FAIL: ${String(error)}` })
