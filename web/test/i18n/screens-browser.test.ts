import { afterAll, beforeAll, expect, test } from 'bun:test'
import { rm } from 'node:fs/promises'
import { locales } from '../../src/i18n/locales'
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

const bundles = { 'pt-BR': pt, en, es }
type Locale = keyof typeof bundles

const texts = (tree: object): string[] =>
  Object.values(tree).flatMap((value) => (typeof value === 'string' ? [value] : texts(value)))
const escape = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

// What the page shows besides the interface text: data from support/app.ts, brand and protocol names.
const data = new Set([
  'zappaz', 'Zappaz', 'MCP', 'Webhooks', 'Store', 'Support', 'SStore', 'SSupport', 'ST', 'SU', 'S', 'CRM', 'ChatGPT', 'ChatGPT (', 'chatgpt.com', 'Integra', 'Old', 'Maria', 'Maria:', 'Ana', 'Silva', 'Ana Silva',
  'Maria Silva', 'maria@example.com', 'messages.update', 'Call', 'https://example.com/hook', 'https://example.com/webhook', 'zappaz_AbC…',
  // The language picker names each language in itself.
  ...locales.map(({ name }) => name),
  'anthropic/claude-haiku-5.5', 'openai/gpt-transcribe', 'voice', 'small', 'https://ai.example.com/v1', 'ai.example.com',
  'BR', 'w1', 'x-api-key', 'list', 'one', 'a', 'status', 'data', 'ok', 'headers',
  // @base-ui/react gives its hidden close button this label and has no option to change it.
  'Dismiss',
])
const dateOrNumber = /^[\d\s/:.,+•…%-]+(?:\s?(?:[AP]M|[ap]\.\sm\.|[ap]\.m\.))?$/

/** Tells whether the catalog of a language, or the data, explains a text on the page. */
function explains(locale: Locale) {
  const exact = new Set<string>()
  const patterns: RegExp[] = []
  // Tags split a sentence into several text nodes.
  for (const text of texts(bundles[locale].catalog).flatMap((value) => value.split(/<\/?\w+\s*\/?>/)).map((part) => part.replace(/\s+/g, ' ').trim())) {
    if (!text.includes('{{')) exact.add(text)
    else if (/\p{L}/u.test(text.replace(/\{\{.*?\}\}/g, ''))) patterns.push(new RegExp(`^${text.split(/\{\{.*?\}\}/).map(escape).join('.+')}$`, 'u'))
  }
  for (const country of Object.values(bundles[locale].countries)) exact.add(country)
  return (text: string) =>
    exact.has(text) || data.has(text) || dateOrNumber.test(text) || exact.has(text.replace(/ \+\d+$/, '')) || patterns.some((pattern) => pattern.test(text))
}

const expected = {
  'pt-BR': {
    messages: [
      ['Esta é uma mensagem de teste enviada pela Zappaz.'],
      [],
      ['Imagem de teste enviada pela Zappaz.', 'Zappaz Teste'],
      ['Vídeo de teste enviado pela Zappaz.'],
      ['Documento de teste enviado pela Zappaz.', 'zappaz-teste.txt', 'Esta é uma mensagem de teste enviada pela Zappaz.'],
      ['Contato', 'de teste Zappaz'],
      ['Google São Paulo', 'Av. Brigadeiro Faria Lima 3477, São Paulo, SP, Brasil'],
    ],
    sessions: ['Sessões', 'Desconectar', 'Conectar', 'Adicionar Sessão'],
    detail: ['Detalhes da sessão', 'Mensagem de teste', 'Configurações da sessão', 'Rejeitar chamadas', 'Criar Webhook', 'Deletar Sessão'],
    signature: 'Informe um nome para ativar a assinatura',
    sent: 'Mensagem de teste enviada',
    usage: ['Uso', 'Últimos 30 dias', 'Total de mensagens: 1.234', '05/03'],
    logs: ['Logs', 'Sem resposta', '04/03/2026, 15:06:07', 'Exibindo', 'de 1.234', 'Próxima'],
    details: 'Visualizar detalhes de messages.update',
    log: ['Detalhes do Log', 'Evento: messages.update', 'Resposta', '2 itens', '1 item', 'Reenviar'],
    keys: ['Chaves de API', 'Sem expiração', '04/03/2026, 15:06', 'Expirada', '2 chaves', 'Use o header x-api-key nas requisições.'],
    users: ['Usuários', 'Administrador', 'Usuário', 'de 1.234'],
    errors: ['O nome do webhook é obrigatório', 'URL inválida', 'Selecione pelo menos um evento'],
    deleteUser: 'O usuário Ana Silva (maria@example.com) será removido permanentemente.',
    deleted: 'Sessão excluída permanentemente',
  },
  en: {
    messages: [
      ['This is a test message sent by Zappaz.'],
      [],
      ['Test image sent by Zappaz.', 'Zappaz Test'],
      ['Test video sent by Zappaz.'],
      ['Test document sent by Zappaz.', 'zappaz-test.txt', 'This is a test message sent by Zappaz.'],
      ['Test', 'Zappaz contact'],
      ['Google São Paulo', 'Av. Brigadeiro Faria Lima 3477, São Paulo, SP, Brazil'],
    ],
    sessions: ['Sessions', 'Disconnect', 'Connect', 'Add session'],
    detail: ['Session details', 'Test message', 'Session settings', 'Reject calls', 'Create webhook', 'Delete session'],
    signature: 'Enter a name to turn on the signature',
    sent: 'Test message sent',
    usage: ['Usage', 'Last 30 days', 'Total messages: 1,234', '03/05'],
    logs: ['Logs', 'No response', '3/4/2026, 3:06:07 PM', 'Showing', 'of 1,234', 'Next'],
    details: 'View details of messages.update',
    log: ['Log details', 'Event: messages.update', 'Response', '2 items', '1 item', 'Resend'],
    keys: ['API keys', 'No expiration', '3/4/26, 3:06 PM', 'Expired', '2 keys', 'Use the x-api-key header in your requests.'],
    users: ['Users', 'Administrator', 'User', 'of 1,234'],
    errors: ['The webhook name is required', 'Invalid URL', 'Select at least one event'],
    deleteUser: 'The user Ana Silva (maria@example.com) will be permanently removed.',
    deleted: 'Session permanently deleted',
  },
  es: {
    messages: [
      ['Este es un mensaje de prueba enviado por Zappaz.'],
      [],
      ['Imagen de prueba enviada por Zappaz.', 'Zappaz Prueba'],
      ['Video de prueba enviado por Zappaz.'],
      ['Documento de prueba enviado por Zappaz.', 'zappaz-prueba.txt', 'Este es un mensaje de prueba enviado por Zappaz.'],
      ['Contacto', 'de prueba Zappaz'],
      ['Google São Paulo', 'Av. Brigadeiro Faria Lima 3477, São Paulo, SP, Brasil'],
    ],
    sessions: ['Sesiones', 'Desconectar', 'Conectar', 'Agregar sesión'],
    detail: ['Detalles de la sesión', 'Mensaje de prueba', 'Configuración de la sesión', 'Rechazar llamadas', 'Crear webhook', 'Eliminar sesión'],
    signature: 'Ingresa un nombre para activar la firma',
    sent: 'Mensaje de prueba enviado',
    usage: ['Uso', 'Últimos 30 días', 'Total de mensajes: 1,234', '5/3'],
    logs: ['Registros', 'Sin respuesta', '4/3/2026, 3:06:07 p.m.', 'Mostrando', 'de 1,234', 'Siguiente'],
    details: 'Ver detalles de messages.update',
    log: ['Detalles del registro', 'Evento: messages.update', 'Respuesta', '2 elementos', '1 elemento', 'Reenviar'],
    keys: ['Claves de API', 'Sin vencimiento', '4/3/26, 3:06 p.m.', 'Vencida', '2 claves', 'Usa el encabezado x-api-key en las solicitudes.'],
    users: ['Usuarios', 'Administrador', 'Usuario', 'de 1,234'],
    errors: ['El nombre del webhook es obligatorio', 'URL no válida', 'Selecciona al menos un evento'],
    deleteUser: 'El usuario Ana Silva (maria@example.com) se eliminará permanentemente.',
    deleted: 'Sesión eliminada permanentemente',
  },
}

// Everything a person can read or hear. Intl puts no-break spaces in times, and Sonner adds its
// shortcut to the name of the notifications.
const readable = `(() => {
  const found = [];
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  for (let node = walker.nextNode(); node; node = walker.nextNode())
    if (!node.parentElement.closest('style, script')) found.push(node.textContent);
  for (const element of document.querySelectorAll('[aria-label], [title], [placeholder], [alt]'))
    for (const name of ['aria-label', 'title', 'placeholder', 'alt']) found.push(element.getAttribute(name) ?? '');
  return [...new Set(found.map((text) => text.replace(/\\s+/g, ' ').replace(' alt+T', '').trim()))].filter((text) => /\\p{L}/u.test(text)) })()`
const visible = (text: string) => `document.body.innerText.replace(/\\s+/g, ' ').includes(${JSON.stringify(text)})`
const decode = (base64: string) => new TextDecoder().decode(Uint8Array.from(atob(base64), (char) => char.charCodeAt(0)))

/** The parts of a test message that a person reads. */
function wording({ message, caption, source, fileName, contact, location }: Record<string, any>) {
  const image = String(source ?? '').startsWith('https://placehold.co/') ? new URL(source).searchParams.get('text') : undefined
  return [message, caption, image, fileName, fileName && decode(source), contact?.firstName, contact?.lastName, location?.name, location?.address].filter(Boolean)
}

test.skipIf(!chrome).each(Object.keys(expected) as Locale[])('every screen is only in %s', async (locale) => {
  const want = expected[locale]
  const { account, auth, sessions, webhooks, apiKeys, users, common, logs } = bundles[locale].catalog
  const catalog = explains(locale)
  const explained = (text: string) => catalog(text) || text === `${app.origin}/mcp`
  const page = await openBrowser()
  const sees = async (list: string[]) => { for (const text of list) await page.until(visible(text)) }
  const onlyActive = async () => expect((await page.evaluate<string[]>(readable)).filter((text) => !explained(text))).toEqual([])
  const goto = async (path: string) => {
    await page.command('Page.navigate', { url: `${app.origin}${path}` })
    await page.until(`location.pathname === ${JSON.stringify(path)} && !!document.querySelector('h1')`)
  }
  // Presses the last enabled button with this name: a dialog comes after the page.
  const press = async (name: string) => {
    const button = `[...document.querySelectorAll('button')].filter((item) => !item.disabled && [item.textContent.trim(), item.getAttribute('aria-label')].includes(${JSON.stringify(name)})).at(-1)`
    await page.until(`!!${button}`)
    await page.evaluate(`(${button}.click(), true)`)
  }
  const dialog = async (name: string, title: string) => {
    await press(name)
    await page.until(`document.querySelector('[role="dialog"] h2')?.textContent === ${JSON.stringify(title)}`)
    await onlyActive()
  }
  const closeDialog = async () => {
    await page.evaluate(`(document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true })), true)`)
    await page.until(`!document.querySelector('[role="dialog"]')`)
  }
  const open = async (selector: string) => {
    await page.until(`!!${selector} && !${selector}.disabled`)
    await page.evaluate(`(${selector}.dispatchEvent(new PointerEvent('pointerdown', { button: 0, pointerType: 'mouse', bubbles: true })), true)`)
  }
  // Opens a select and takes an option, as a person does with a mouse.
  const choose = async (trigger: number, option: number) => {
    await open(`document.querySelectorAll('[role="combobox"]')[${trigger}]`)
    await page.until(`document.querySelectorAll('[role="option"]').length > ${option}`)
    await onlyActive()
    await page.evaluate(`(document.querySelectorAll('[role="option"]')[${option}].click(), true)`)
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
    await page.evaluate(`([...document.querySelectorAll('p, h2, h3, span')].find((item) => item.textContent === ${JSON.stringify(sessions.add.title)}).click(), true)`)
    await page.until(`!!document.querySelector('[role="dialog"] h2')`)
    await onlyActive()

    await goto('/sessions/s1')
    await sees(want.detail)
    await onlyActive()
    await fill('#signature-name', '')
    await sees([want.signature])
    await dialog(sessions.rename.open, sessions.rename.title)
    await closeDialog()
    await dialog(webhooks.create.title, webhooks.create.title)
    await press(webhooks.headers.add)
    await press(common.save)
    await sees(want.errors)
    await onlyActive()
    await closeDialog()
    await dialog(webhooks.card.edit.replace('{{name}}', 'CRM'), webhooks.edit.title)
    await closeDialog()
    await dialog(webhooks.card.delete.replace('{{name}}', 'CRM'), webhooks.delete.title)
    await closeDialog()

    // The person who receives a test message reads the sender's language.
    await fill('input[type="tel"]', '+55 11 99999-9999')
    app.requests.length = 0
    for (const type of want.messages.keys()) {
      if (type) await choose(0, type)
      await press(sessions.testMessage.sendLabel)
      for (let wait = 0; app.requests.length <= type && wait < 100; wait++) await Bun.sleep(20)
    }
    await sees([sessions.sent.test])
    expect(app.requests.map(({ body }) => wording(body))).toEqual(want.messages)
    await onlyActive()

    await dialog(sessions.delete.submit, sessions.delete.confirmTitle)
    await press(sessions.delete.submit)
    await page.until(`location.pathname === '/sessions'`)
    await sees([want.deleted])

    await goto('/use')
    await onlyActive()
    await choose(1, 0)
    await sees(want.usage)
    await onlyActive()

    await goto('/logs')
    await onlyActive()
    await choose(0, 0)
    await choose(1, 0)
    await sees(want.logs)
    await onlyActive()
    await press(want.details)
    await sees(want.log)
    await onlyActive()
    await press(logs.resend.submit)
    await sees([logs.resend.done])

    await goto('/api-keys')
    await sees(want.keys)
    await onlyActive()
    await dialog(apiKeys.new, apiKeys.create.title)
    await press(apiKeys.create.submit)
    await sees([apiKeys.create.nameRequired, apiKeys.create.accessRequired])
    await onlyActive()
    await closeDialog()
    await open(`document.querySelector('button[aria-label=${JSON.stringify(apiKeys.table.actionsFor.replace('{{name}}', 'Integra'))}]')`)
    await page.until(`!!document.querySelector('[role="menuitem"]')`)
    await page.evaluate(`(document.querySelector('[role="menuitem"]').click(), true)`)
    await sees([apiKeys.revoke.confirm.replace('{{name}}', 'Integra')])
    await onlyActive()
    await closeDialog()
    await press(apiKeys.connected.disconnectFor.replace('{{app}}', 'ChatGPT').replace('{{session}}', 'Store'))
    await sees([apiKeys.connected.confirmTitle, apiKeys.connected.description])
    await onlyActive()

    await goto('/account')
    const { ai } = account
    await sees([ai.title, ai.translates, ai.needsKey, ai.keySaved, ai.keyEnding.replace('{{hint}}', '9f2c')])
    await onlyActive()
    await dialog(ai.add, ai.addTitle)
    await sees([ai.notice])
    await press(ai.submit)
    await sees([ai.keyRequired])
    // The first select of the page is the language.
    await choose(1, 3)
    await fill('input[name="apiKey"]', 'a b')
    await press(ai.submit)
    await sees([ai.addressHelp, ai.addressInvalid, ai.keyInvalid, ai.modelRequired])
    await onlyActive()
    await closeDialog()
    const named = (text: string) => text.replace('{{provider}}', 'OpenRouter').replace('{{model}}', 'anthropic/claude-haiku-5.5')
    // The buttons also name the end of the key.
    const exact = (text: string) => named(text.replace('{{model}}', '{{model}}, …9f2c'))
    await dialog(exact(ai.editFor), named(ai.editTitle))
    await closeDialog()
    await dialog(exact(ai.removeFor), ai.removeTitle)
    await sees([exact(ai.removeConfirm), ai.removeTranslates])
    await closeDialog()
    await press(exact(ai.testFor))
    await sees([named(ai.testDone)])
    await onlyActive()

    const oauth = Object.fromEntries(Object.entries(auth.oauth).map(([name, text]) => [name, text.replaceAll('{{app}}', 'ChatGPT').replaceAll('{{company}}', 'OpenAI')]))
    await goto('/oauth/authorize')
    await sees([oauth.title, oauth.can, oauth.read, oauth.send, oauth.manage, oauth.transcribe, oauth.data, oauth.warning, oauth.allow, oauth.deny, oauth.otherAccount])
    await onlyActive()

    await goto('/users')
    await sees(want.users)
    await onlyActive()
    await dialog(users.create.title, users.create.title)
    await press(users.create.submit)
    await sees([users.form.firstNameRequired, users.form.emailInvalid])
    await onlyActive()
    await closeDialog()
    await dialog(users.table.edit.replace('{{name}}', 'Ana Silva'), users.edit.title)
    await closeDialog()
    await dialog(users.table.delete.replace('{{name}}', 'Ana Silva'), users.delete.title)
    await sees([want.deleteUser])
  } finally { await page.close() }
}, 90000)
