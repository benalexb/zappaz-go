import '../support/pt-br'
import { QueryClient } from '@tanstack/react-query'
import { createStore, Provider } from 'jotai'
import { queryClientAtom } from 'jotai-tanstack-query'
import { createRoot } from 'react-dom/client'
import MessageBubble from '../../src/components/chat/message-bubble'
import { activateLocale } from '../../src/i18n'
import es from '../../src/locales/es'
import { mockMessage } from '../chat/mock-data'

// Copies placeholder messages through the menu, in the language that is active at that moment.
const root = createRoot(document.getElementById('root')!)
const store = createStore()
store.set(queryClientAtom, new QueryClient())
let copied = ''
Object.defineProperty(navigator, 'clipboard', {
  value: {
    writeText: async (text: string) => {
      copied = text
    },
  },
})
const until = async (condition: () => boolean, label: string) => {
  for (let attempt = 0; attempt < 200; attempt++) {
    if (condition()) return
    await new Promise((resolve) => setTimeout(resolve, 20))
  }
  throw new Error(`${label}, copied "${copied}": ${document.body.innerText}`)
}
const copy = async (expected: string) => {
  const trigger = document.querySelector<HTMLElement>('[data-slot="dropdown-menu-trigger"]')!
  trigger.dispatchEvent(
    new PointerEvent('pointerdown', { button: 0, pointerType: 'mouse', bubbles: true }),
  )
  const item = () =>
    document
      .querySelector('[role="menuitem"] .lucide-copy')
      ?.closest<HTMLElement>('[role="menuitem"]')
  await until(() => !!item(), 'menu closed')
  if (item()!.hasAttribute('data-disabled')) throw new Error(`copy is disabled for ${expected}`)
  item()!.click()
  await until(() => copied === expected && !item(), `expected "${expected}"`)
}
const show = async (message: Parameters<typeof mockMessage>[2]) => {
  root.render(
    <Provider store={store}>
      <MessageBubble
        key={JSON.stringify(message)}
        message={mockMessage(1, '22222222-2222-4222-8222-222222222222', message)}
      />
    </Provider>,
  )
  await until(() => !!document.querySelector('[data-slot="dropdown-menu-trigger"]'), 'no message')
}

async function run() {
  await show({
    type: 'system',
    text: 'Contact blocked',
    system: { kind: 'block_contact', duration: null, blocked: true },
  })
  await copy('Contato bloqueado')
  activateLocale('es', es)
  await until(() => document.body.innerText.includes('Contacto bloqueado'), 'not translated')
  await copy('Contacto bloqueado')
  root.render(null)
  await until(() => !document.querySelector('[data-slot="dropdown-menu-trigger"]'), 'old message')
  await show({
    type: 'location',
    text: null,
    location: {
      latitude: 1,
      longitude: 2,
      name: null,
      address: null,
      thumbnail: null,
      ended: true,
    },
  })
  await copy('Ubicación en tiempo real finalizada')
}

run().then(
  () => {
    root.unmount()
    document.body.textContent = 'ok'
  },
  (error) => {
    document.body.textContent = `FAIL ${error}`
  },
)
