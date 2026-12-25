import { afterAll, beforeAll, expect, test } from 'bun:test'
import { rm } from 'node:fs/promises'
import en from '../../src/locales/en'
import es from '../../src/locales/es'
import pt from '../../src/locales/pt-BR'
import { buildApp, serveApp } from '../support/app'
import { openBrowser } from '../support/browser'
import { chrome } from '../support/chrome'

let output = ''
let app: ReturnType<typeof serveApp>

beforeAll(async () => {
  if (!chrome) return
  output = await buildApp()
  app = serveApp(output)
}, 60000)

afterAll(async () => {
  app?.stop()
  if (output) await rm(output, { recursive: true, force: true })
})

const catalogs = { 'pt-BR': pt.catalog, en: en.catalog, es: es.catalog }
type Locale = keyof typeof catalogs

const texts = (tree: object): string[] =>
  Object.values(tree).flatMap((value) => (typeof value === 'string' ? [value] : texts(value)))
const own = (locale: Locale) => new Set(texts(catalogs[locale]))
// ui/dialog.tsx and ui/sheet.tsx still say this until the chat is converted (#29).
const pending = ['Fechar']
/** Text that only another language uses. */
function foreign(locale: Locale) {
  const active = own(locale)
  return Object.values(catalogs).flatMap(texts).filter((text) => !active.has(text) && !pending.includes(text))
}

const expected = {
  'pt-BR': {
    sessions: ['Sessões', 'Desconectar', 'Conectar', 'Adicionar Sessão'],
    detail: ['Detalhes da sessão', 'Mensagem de teste', 'Configurações da sessão', 'Rejeitar chamadas', 'Criar Webhook', 'Deletar Sessão'],
    signature: 'Informe um nome para ativar a assinatura',
    test: 'Esta é uma mensagem de teste enviada pela Zappaz.',
    sent: 'Mensagem de teste enviada',
    usage: ['Uso', 'Últimos 30 dias', 'Total de mensagens: 1.234', '05/03'],
    logs: ['Logs', 'Sem resposta', '04/03/2026, 15:06:07', 'Exibindo', 'de 1.234', 'Próxima'],
    details: 'Visualizar detalhes de messages.update',
    log: ['Detalhes do Log', 'Evento: messages.update', 'Resposta', '2 itens', '1 item', 'Reenviar'],
    keys: ['Chaves de API', 'Sem expiração', '04/03/2026, 15:06', 'Expirada', '2 chaves', 'Use o header x-api-key nas requisições.'],
    users: ['Usuários', 'Administrador', 'Usuário', 'de 1.234'],
  },
  en: {
    sessions: ['Sessions', 'Disconnect', 'Connect', 'Add session'],
    detail: ['Session details', 'Test message', 'Session settings', 'Reject calls', 'Create webhook', 'Delete session'],
    signature: 'Enter a name to turn on the signature',
    test: 'This is a test message sent by Zappaz.',
    sent: 'Test message sent',
    usage: ['Usage', 'Last 30 days', 'Total messages: 1,234', '03/05'],
    logs: ['Logs', 'No response', '3/4/2026, 3:06:07 PM', 'Showing', 'of 1,234', 'Next'],
    details: 'View details of messages.update',
    log: ['Log details', 'Event: messages.update', 'Response', '2 items', '1 item', 'Resend'],
    keys: ['API keys', 'No expiration', '3/4/26, 3:06 PM', 'Expired', '2 keys', 'Use the x-api-key header in your requests.'],
    users: ['Users', 'Administrator', 'User', 'of 1,234'],
  },
  es: {
    sessions: ['Sesiones', 'Desconectar', 'Conectar', 'Agregar sesión'],
    detail: ['Detalles de la sesión', 'Mensaje de prueba', 'Configuración de la sesión', 'Rechazar llamadas', 'Crear webhook', 'Eliminar sesión'],
    signature: 'Ingresa un nombre para activar la firma',
    test: 'Este es un mensaje de prueba enviado por Zappaz.',
    sent: 'Mensaje de prueba enviado',
    usage: ['Uso', 'Últimos 30 días', 'Total de mensajes: 1,234', '5/3'],
    logs: ['Registros', 'Sin respuesta', '4/3/2026, 3:06:07 p.m.', 'Mostrando', 'de 1,234', 'Siguiente'],
    details: 'Ver detalles de messages.update',
    log: ['Detalles del registro', 'Evento: messages.update', 'Respuesta', '2 elementos', '1 elemento', 'Reenviar'],
    keys: ['Claves de API', 'Sin vencimiento', '4/3/26, 3:06 p.m.', 'Vencida', '2 claves', 'Usa el encabezado x-api-key en las solicitudes.'],
    users: ['Usuarios', 'Administrador', 'Usuario', 'de 1,234'],
  },
}

// Everything a person can read or hear. Intl puts no-break spaces in times.
const readable = `(() => {
  const found = [];
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  for (let node = walker.nextNode(); node; node = walker.nextNode())
    if (!node.parentElement.closest('style, script')) found.push(node.textContent);
  for (const element of document.querySelectorAll('[aria-label], [title], [placeholder], [alt]'))
    for (const name of ['aria-label', 'title', 'placeholder', 'alt']) found.push(element.getAttribute(name) ?? '');
  return found.map((text) => text.replace(/\\s+/g, ' ').trim()).filter(Boolean) })()`
const visible = (text: string) => `document.body.innerText.replace(/\\s+/g, ' ').includes(${JSON.stringify(text)})`

test.skipIf(!chrome).each(Object.keys(expected) as Locale[])('every screen is only in %s', async (locale) => {
  const want = expected[locale]
  const others = foreign(locale)
  const page = await openBrowser()
  const sees = async (list: string[]) => { for (const text of list) await page.until(visible(text)) }
  const onlyActive = async () => expect((await page.evaluate<string[]>(readable)).filter((text) => others.includes(text))).toEqual([])
  const goto = async (path: string) => {
    await page.command('Page.navigate', { url: `${app.origin}${path}` })
    await page.until(`location.pathname === ${JSON.stringify(path)} && !!document.querySelector('h1')`)
  }
  // Opens a select and takes its first option, as a person does with a mouse.
  const chooseFirst = async (trigger: number) => {
    const item = `document.querySelectorAll('[role="combobox"]')[${trigger}]`
    await page.until(`!!${item} && !${item}.disabled`)
    await page.evaluate(`(${item}.dispatchEvent(new PointerEvent('pointerdown', { button: 0, pointerType: 'mouse', bubbles: true })), true)`)
    await page.until(`!!document.querySelector('[role="option"]')`)
    await onlyActive()
    await page.evaluate(`(document.querySelector('[role="option"]').click(), true)`)
    await page.until(`!document.querySelector('[role="option"]')`)
  }
  const fill = async (selector: string, value: string) => {
    await page.evaluate(`(() => {
      const input = document.querySelector(${JSON.stringify(selector)});
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, ${JSON.stringify(value)});
      input.dispatchEvent(new Event('input', { bubbles: true }));
      return true })()`)
  }
  try {
    await page.command('Page.enable')
    await page.command('Emulation.setTimezoneOverride', { timezoneId: 'UTC' })
    await page.command('Page.addScriptToEvaluateOnNewDocument', { source: `localStorage.setItem('zappaz-locale', '${locale}')` })

    await goto('/sessions')
    await sees(want.sessions)
    await onlyActive()

    await goto('/sessions/s1')
    await sees(want.detail)
    await onlyActive()
    await fill('#signature-name', '')
    await sees([want.signature])
    // The person who receives it reads the sender's language.
    await fill('input[type="tel"]', '+55 11 99999-9999')
    const send = `document.querySelector('button[aria-label=${JSON.stringify(catalogs[locale].sessions.testMessage.sendLabel)}]')`
    await page.until(`!${send}.disabled`)
    app.requests.length = 0
    await page.evaluate(`(${send}.click(), true)`)
    await sees([want.sent])
    expect(app.requests.map(({ path, body }) => [path, body.message])).toEqual([['/api/v1/session/s1/message/text', want.test]])

    await goto('/use')
    await onlyActive()
    await chooseFirst(1)
    await sees(want.usage)
    await onlyActive()

    await goto('/logs')
    await onlyActive()
    await chooseFirst(0)
    await chooseFirst(1)
    await sees(want.logs)
    await onlyActive()
    await page.evaluate(`(document.querySelector('button[aria-label=${JSON.stringify(want.details)}]').click(), true)`)
    await sees(want.log)
    await onlyActive()

    await goto('/api-keys')
    await sees(want.keys)
    await onlyActive()

    await goto('/users')
    await sees(want.users)
    await onlyActive()
  } finally { await page.close() }
}, 60000)
