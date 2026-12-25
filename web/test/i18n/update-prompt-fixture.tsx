import '../support/pt-br'
import { createRoot } from 'react-dom/client'
import { toast } from 'sonner'
import PwaUpdatePrompt from '../../src/components/pwa-update-prompt'
import { Toaster } from '../../src/components/ui/sonner'
import { activateLocale } from '../../src/i18n'
import es from '../../src/locales/es'
import ptBR from '../../src/locales/pt-BR'

// The test replaces virtual:pwa-register/react with a worker that always has an update waiting.
const root = createRoot(document.getElementById('root')!)
const until = async (condition: () => boolean, label: string) => {
  for (let attempt = 0; attempt < 200; attempt++) {
    if (condition()) return
    await new Promise((resolve) => setTimeout(resolve, 20))
  }
  throw new Error(`${label}: ${document.body.innerText}`)
}
const toasts = () => [...document.querySelectorAll<HTMLElement>('[data-sonner-toast]')]

async function run() {
  root.render(<><Toaster /><PwaUpdatePrompt /></>)
  await until(() => toasts().length === 1 && toasts()[0].innerText.includes('Nova versão disponível'), 'notice missing')
  const notice = toasts()[0]
  if (!document.querySelector('section[aria-label^="Notificações"]')) throw new Error('region label missing')
  activateLocale('es', es)
  await until(() => notice.innerText.includes('Nueva versión disponible') && notice.innerText.includes('Actualizar ahora'), 'notice not translated')
  // Longer than a dismissal takes, to show that the same notice stays.
  await new Promise((resolve) => setTimeout(resolve, 600))
  if (toasts().length !== 1 || toasts()[0] !== notice || notice.dataset.removed === 'true') throw new Error('notice was replaced')
  ;[...notice.querySelectorAll('button')].find((button) => button.textContent === 'Más tarde')!.click()
  await until(() => toasts().length === 0, 'notice not dismissed')

  // Sonner schedules a second dismissal of the first notice. It would also remove the next one, which has the same id.
  await new Promise((resolve) => setTimeout(resolve, 600))
  // Swiped away: a later language change must not bring it back.
  root.render(<><Toaster /><PwaUpdatePrompt key="again" /></>)
  await until(() => toasts().length === 1, 'second notice missing')
  toast.dismiss('pwa-update')
  await until(() => toasts().length === 0, 'second notice not dismissed')
  activateLocale('pt-BR', ptBR)
  await new Promise((resolve) => setTimeout(resolve, 600))
  if (toasts().length !== 0) throw new Error('a dismissed notice came back')
  document.body.textContent = 'ok'
}
run().catch((error) => { document.body.textContent = `FAIL: ${error instanceof Error ? error.stack : String(error)}` })
