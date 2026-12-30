import { afterAll, afterEach, beforeAll, beforeEach, expect, test } from 'bun:test'
import { rm } from 'node:fs/promises'
import en from '../../src/locales/en'
import es from '../../src/locales/es'
import ptBR from '../../src/locales/pt-BR'
import { buildApp } from '../support/app'
import { openBrowser } from '../support/browser'
import { chrome } from '../support/chrome'
import { serveChat } from './chat-server'

let output = ''
let server: ReturnType<typeof serveChat>

beforeAll(async () => {
  if (!chrome) return
  output = await buildApp()
}, 60000)
beforeEach(() => {
  if (chrome) server = serveChat(output)
})
afterEach(() => server?.stop(true))
afterAll(async () => {
  if (output) await rm(output, { recursive: true, force: true })
})

type Tree = { [key: string]: string | Tree }
const texts = (tree: Tree): string[] => Object.values(tree).flatMap((value) => typeof value === 'string' ? [value] : texts(value))
const portuguese = new Set(texts(ptBR.catalog))

// A 1×1 PNG.
const pixel = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='

// What a person reads or hears on the page.
const collect = `(() => {
  const found = new Set()
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT)
  while (walker.nextNode()) if (!/^(SCRIPT|STYLE)$/.test(walker.currentNode.parentElement.tagName)) found.add(walker.currentNode.textContent.trim())
  for (const element of document.querySelectorAll('[aria-label],[title],[alt],[placeholder]'))
    for (const name of ['aria-label', 'title', 'alt', 'placeholder']) if (element.getAttribute(name)) found.add(element.getAttribute(name))
  return [...found]
})()`
const button = (label: string) => `[...document.querySelectorAll('button')].find((item) => (item.getAttribute('aria-label') ?? item.textContent.trim()) === ${JSON.stringify(label)})`
const text = (value: string) => `document.body?.innerText.includes(${JSON.stringify(value)})`
const attribute = (name: string, value: string) => `!!document.querySelector('[${name}=' + JSON.stringify(${JSON.stringify(value)}) + ']')`
const buttonWith = (part: string) => `[...document.querySelectorAll('button')].find((item) => item.textContent.includes(${JSON.stringify(part)}))`

async function openChat(language: string) {
  const browser = await openBrowser()
  await browser.command('Page.enable')
  await browser.command('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 1, mobile: true })
  await browser.command('Emulation.setUserAgentOverride', { userAgent: 'zappaz-test Chrome', acceptLanguage: language })
  await browser.command('Page.navigate', { url: `${server.url.origin}/chat` })
  const click = async (label: string) => {
    await browser.until(`!!${button(label)}`)
    await browser.evaluate(`(${button(label)}.click(), true)`)
  }
  return { ...browser, click }
}

test.skipIf(!chrome).each([
  ['en', {
    catalog: en.catalog,
    list: ['Conversations', '5 conversations', 'Unread', 'Labels'],
    filters: ['Search name, phone, or JID', 'Filter conversations', 'Actions for the conversation with Marina Costa', '2 unread messages'],
    history: ['Message deleted', 'Quoted message', 'Edited', 'Contact: ', '1 participant · Votes received. To vote, use WhatsApp.', 'Quantity: 2', 'R$1,234.56'],
    day: /^[A-Z][a-z]+ \d{1,2}, \d{4}$/,
    composer: ['Write a message…', 'Select attachment', 'Record audio', 'Quick messages', 'Send message'],
    dog: 'dog',
    empty: 'Files that are empty or larger than 1 MiB cannot be added. Select other files.',
    prepare: ['Prepare to send', '1 file · up to 1 MiB per file · one caption each', 'Add a caption…'],
    tools: ['Filter', 'Sticker', 'Watermark'],
    cancelEdit: 'Cancel',
    languages: ['Interface language (English)', 'Brazilian Portuguese'],
    on: 'Translation: received messages in English',
    failed: 'The provider is limiting your requests.',
    gallery: ['Media from Marina Costa', 'Conversation thumbnails', 'Download file', 'Next media'],
  }],
  ['es', {
    catalog: es.catalog,
    list: ['Conversaciones', '5 conversaciones', 'No leídas', 'Etiquetas'],
    filters: ['Buscar nombre, teléfono o JID', 'Filtrar conversaciones', 'Acciones de la conversación con Marina Costa', '2 mensajes no leídos'],
    history: ['Mensaje eliminado', 'Mensaje citado', 'Editado', 'Contacto: ', '1 participante · Votos recibidos. Para votar, usa WhatsApp.', 'Cantidad: 2', 'BRL 1,234.56'],
    day: /^\d{1,2} de [a-z]+ de \d{4}$/,
    composer: ['Escribe un mensaje…', 'Seleccionar adjunto', 'Grabar audio', 'Mensajes rápidos', 'Enviar mensaje'],
    dog: 'perro',
    empty: 'No se pueden agregar archivos vacíos o de más de 1 MiB. Selecciona otros archivos.',
    prepare: ['Preparar envío', '1 archivo · hasta 1 MiB por archivo · leyenda individual', 'Agrega una leyenda…'],
    tools: ['Filtros', 'Stickers', 'Marca de agua'],
    cancelEdit: 'Cancelar',
    languages: ['Idioma de la interfaz (Español)', 'Portugués de Brasil'],
    on: 'Traducción: mensajes recibidos en Español',
    failed: 'El proveedor está limitando tus solicitudes.',
    gallery: ['Multimedia de Marina Costa', 'Miniaturas de la conversación', 'Descargar archivo', 'Archivo siguiente'],
  }],
] as const)('the list, the history, the composer and the gallery speak %s', async (language, expected) => {
  const page = await openChat(language)
  const { chat } = expected.catalog
  // The last one is the name of a contact in the mock data.
  const own = new Set([...texts(expected.catalog), 'Contato compartilhado'])
  const plain = (value: string) => value.replace(/\s/g, ' ')
  /** Checks that the page has the texts, and none that only the Portuguese catalogs have. */
  const reads = async (wanted: readonly string[]) => {
    const found = (await page.evaluate<string[]>(collect)).map(plain)
    expect(wanted.filter((value) => !found.some((item) => item.includes(value.trim())))).toEqual([])
    expect(found.filter((value) => portuguese.has(value) && !own.has(value))).toEqual([])
    return found
  }
  const attach = (content: string, name = 'notes.txt', type = 'text/plain') => `(() => {
    const files = new DataTransfer()
    files.items.add(new File([${content}], '${name}', { type: '${type}' }))
    const input = document.querySelector('input[type="file"]')
    input.files = files.files
    input.dispatchEvent(new Event('change', { bubbles: true }))
    return true })()`
  try {
    await page.until(text(chat.session.select))
    // A menu opens on a pointer press, not on click().
    await page.evaluate(`(${buttonWith(chat.session.select)}.dispatchEvent(new PointerEvent('pointerdown', { button: 0, pointerType: 'mouse', bubbles: true })), true)`)
    await page.until(`!!document.querySelector('[role="menuitem"]')`)
    await page.evaluate(`(document.querySelector('[role="menuitem"]').click(), true)`)
    await page.until(text('Rafael Almeida'))
    await page.until(`!document.querySelector('[role="menu"]')`)
    await reads([...expected.list, ...expected.filters])

    await page.evaluate(`(${buttonWith('Marina Costa')}.click(), true)`)
    await page.until(`!!document.querySelector('textarea')`)
    await page.until(text(expected.history[0]))
    const history = await reads([...expected.history, ...expected.composer])
    // The first message is two days older, so there are two day separators.
    expect(history.filter((value) => expected.day.test(value))).toHaveLength(2)

    // The dialog gives the focus back to the button that opened it, whatever its label says.
    await page.click(expected.catalog.ui.youtube.expand)
    await page.click(expected.catalog.ui.youtube.minimize)
    await page.until(`!document.querySelector('dialog[open]')`)
    await page.until(`document.activeElement.getAttribute('aria-label') === ${JSON.stringify(expected.catalog.ui.youtube.expand)}`)

    // The search knows the words of the language, not only the labels of the picker.
    await page.click(chat.emoji.select)
    await page.until(`!!document.querySelector('[data-epr-part="search-input"]') && ${text('😀')}`)
    expect(await page.evaluate(text('🐶'))).toBe(false)
    await page.evaluate(`(() => {
      const search = document.querySelector('[data-epr-part="search-input"]')
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(search, '${expected.dog}')
      search.dispatchEvent(new Event('input', { bubbles: true }))
      return true })()`)
    await page.until(text('🐶'))
    await page.click(chat.emoji.select)

    await page.evaluate(attach(`''`))
    await page.until(text(expected.empty))
    await page.evaluate(attach(`'hello'`))
    await page.until(attribute('placeholder', chat.attachments.captionPlaceholder))
    await reads(expected.prepare)
    await page.click(chat.attachments.cancel)
    await page.click(chat.attachments.discard)

    await page.evaluate(attach(`Uint8Array.from(atob('${pixel}'), (item) => item.charCodeAt(0))`, 'pixel.png', 'image/png'))
    await page.click(chat.attachments.edit)
    await page.until(`!!document.querySelector('.iu-rail__label')`)
    await reads(expected.tools)
    // The first press asks to discard the edit, and then the files.
    await page.click(expected.cancelEdit)
    await page.click(chat.attachments.discard)
    await page.click(chat.attachments.cancel)
    await page.click(chat.attachments.discard)

    // The bubbles show the translation of what was received, and what went wrong.
    await page.click(chat.translation.menu)
    await page.until(`!!document.querySelector('[role="dialog"] [role="switch"]:enabled')`)
    await reads([chat.translation.incoming, chat.translation.incomingHint, chat.translation.readIn, ...expected.languages])
    await page.evaluate(`(document.querySelector('[role="dialog"] [role="switch"]').click(), true)`)
    await page.until(text(`[${language}] Olá! Tudo bem?`))
    await page.until(text(expected.failed))
    await reads([chat.translation.translated, chat.translation.showOriginal, chat.translation.notTranslated, chat.translation.failed, expected.on])
    await page.evaluate(`(document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true })), true)`)
    await page.until(`!document.querySelector('[role="dialog"] [role="switch"]')`)

    await page.click(chat.file.openImage)
    await page.until(`!!document.querySelector('[data-slot="media-gallery"]')`)
    await reads(expected.gallery)
  } finally {
    await page.close()
  }
}, 60000)
