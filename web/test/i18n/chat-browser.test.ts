import { afterAll, afterEach, beforeAll, beforeEach, expect, test } from 'bun:test'
import { rm } from 'node:fs/promises'
import en from '../../src/locales/en'
import es from '../../src/locales/es'
import ptBR from '../../src/locales/pt-BR'
import { buildApp } from '../support/app'
import { openBrowser } from '../support/browser'
import { chrome } from '../support/chrome'
import { mockConversations, mockSessionId } from '../chat/mock-data'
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

const attach = (content: string, name = 'notes.txt', type = 'text/plain') => `(() => {
  const files = new DataTransfer()
  files.items.add(new File([${content}], '${name}', { type: '${type}' }))
  const input = document.querySelector('input[type="file"]')
  input.files = files.files
  input.dispatchEvent(new Event('change', { bubbles: true }))
  return true })()`
const image = `Uint8Array.from(atob('${pixel}'), (item) => item.charCodeAt(0))`

/** Attaches a file as soon as the chat takes one: it refuses them until it knows the size limit. */
const attached = (...file: Parameters<typeof attach>) =>
  `${attribute('placeholder', en.catalog.chat.attachments.captionPlaceholder)} || (${attach(...file)}, false)`

async function openChat(language: string, origin = server.url.origin, before = '') {
  const browser = await openBrowser()
  await browser.command('Page.enable')
  await browser.command('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 1, mobile: true })
  await browser.command('Emulation.setUserAgentOverride', { userAgent: 'zappaz-test Chrome', acceptLanguage: language })
  if (before) await browser.command('Page.addScriptToEvaluateOnNewDocument', { source: before })
  await browser.command('Page.navigate', { url: `${origin}/chat` })
  const click = async (label: string) => {
    await browser.until(`!!${button(label)}`)
    await browser.evaluate(`(${button(label)}.click(), true)`)
  }
  /** Opens the first session. */
  const openSession = async (label: string) => {
    await browser.until(text(label))
    // A menu opens on a pointer press, not on click().
    await browser.evaluate(`(${buttonWith(label)}.dispatchEvent(new PointerEvent('pointerdown', { button: 0, pointerType: 'mouse', bubbles: true })), true)`)
    await browser.until(`!!document.querySelector('[role="menuitem"]')`)
    await browser.evaluate(`(document.querySelector('[role="menuitem"]').click(), true)`)
    await browser.until(text('Rafael Almeida'))
    await browser.until(`!document.querySelector('[role="menu"]')`)
  }
  return { ...browser, click, openSession }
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
    writing: ['Sending in French', 'Translation to French. Check it, then send it.'],
    both: 'Translation: what you write, and received messages in English',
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
    on: 'Traducción: mensajes recibidos en español',
    writing: ['Enviando en francés', 'Traducción a francés. Revísala y envíala.'],
    both: 'Traducción: lo que escribes, y mensajes recibidos en español',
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
  try {
    await page.openSession(chat.session.select)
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

    await page.evaluate(attach(image, 'pixel.png', 'image/png'))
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
    await reads([chat.writing.switch, chat.writing.hint, chat.translation.incoming, chat.translation.incomingHint, chat.translation.readIn, ...expected.languages])
    await page.evaluate(`(document.querySelectorAll('[role="dialog"] [role="switch"]')[1].click(), true)`)
    await page.until(text(`[${language}] Olá! Tudo bem?`))
    await page.until(text(expected.failed))
    await reads([chat.translation.translated, chat.translation.showOriginal, chat.translation.notTranslated, chat.translation.failed, expected.on])
    await page.evaluate(`(document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true })), true)`)
    // The other switch asks which language the messages are in, and then the draft is translated before it is sent.
    await page.evaluate(`(document.querySelector('[role="dialog"] [role="switch"]').click(), true)`)
    await page.until(text(expected.writing[0]))
    await page.evaluate(`(document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true })), true)`)
    await page.until(`!document.querySelector('[role="dialog"] [role="switch"]')`)
    await page.evaluate(`(() => {
      const field = document.querySelector('textarea')
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set.call(field, 'Hello')
      field.dispatchEvent(new Event('input', { bubbles: true }))
      return true })()`)
    await page.click(chat.writing.translate)
    await page.until(`document.querySelector('textarea').value === '[fr] Hello'`)
    await reads([expected.writing[1], chat.writing.back, chat.composer.send, expected.both])
    await page.click(chat.writing.back)
    await page.until(`document.querySelector('textarea').value === 'Hello'`)
    // The bubble has what the other person got, and shows what was typed, also after a reload.
    await page.click(chat.writing.translate)
    await page.until(`document.querySelector('textarea').value === '[fr] Hello'`)
    await Bun.sleep(600)
    // A shared contact has a button with the same name.
    await page.evaluate(`(document.querySelector('button[type="submit"]').click(), true)`)
    await page.until(`${text('[fr] Hello')} && document.querySelector('textarea').value === ''`)
    await page.click(chat.writing.showTyped)
    await page.until(`document.querySelector('[data-slot="message-original"]').closest('[data-message-id]').innerText.includes('Hello') && !${text('[fr] Hello')}`)
    await reads([chat.writing.typed, chat.writing.showSent])
    // The text of a voice message is there, also after a reload.
    await page.click(chat.transcript.start)
    await page.until(text('Olá de viva voz'))
    await reads([chat.transcript.title, chat.transcript.ready])
    await page.command('Page.reload')
    await page.openSession(chat.session.select)
    await page.evaluate(`(${buttonWith('Marina Costa')}.click(), true)`)
    await page.click(chat.writing.showTyped)
    await page.until(text(chat.writing.typed))
    await page.until(text('Olá de viva voz'))
    await reads([chat.transcript.title])
    // The draft of another person who used this tab is gone, and so is what they typed.
    await page.evaluate(`(() => {
      const key = '${mockSessionId}/${mockConversations[0].id}'
      sessionStorage.setItem('zappaz.chat.drafts', JSON.stringify({ [key]: 'secret' }))
      sessionStorage.setItem('zappaz.chat.draft-translations', JSON.stringify({ [key]: { original: 'private', language: 'fr', text: 'secret', same: false } }))
      sessionStorage.setItem('zappaz.chat.drafts-owner', 'somebody else')
      return true })()`)
    await page.command('Page.reload')
    await page.openSession(chat.session.select)
    await page.evaluate(`(${buttonWith('Marina Costa')}.click(), true)`)
    await page.until(`!!document.querySelector('textarea')`)
    expect(await page.evaluate(`document.querySelector('textarea').value + sessionStorage.getItem('zappaz.chat.drafts') + sessionStorage.getItem('zappaz.chat.draft-translations')`)).toBe('nullnull')
    // The own draft stays.
    await page.evaluate(`(() => {
      const field = document.querySelector('textarea')
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set.call(field, 'mine')
      field.dispatchEvent(new Event('input', { bubbles: true }))
      return true })()`)
    await page.command('Page.reload')
    await page.openSession(chat.session.select)
    await page.evaluate(`(${buttonWith('Marina Costa')}.click(), true)`)
    await page.until(`document.querySelector('textarea')?.value === 'mine'`)

    await page.click(chat.file.openImage)
    await page.until(`!!document.querySelector('[data-slot="media-gallery"]')`)
    await reads(expected.gallery)
  } finally {
    await page.close()
  }
}, 60000)

test.skipIf(!chrome)('a part of the chat that cannot load leaves the rest of the chat in use', async () => {
  const { chat, layout } = en.catalog
  const failing = serveChat(output, { broken: /\/assets\/(emoji-picker-panel|attachment-image-editor|pdf-document)-/ })
  const page = await openChat('en', failing.url.origin)
  const failed = text(layout.error.content)
  try {
    await page.openSession(chat.session.select)
    await page.evaluate(`(${buttonWith('Marina Costa')}.click(), true)`)
    await page.click(chat.emoji.select)
    await page.until(failed)
    await page.click(chat.emoji.select)
    await page.until(`!${failed} && !!document.querySelector('textarea')`)

    // The file is still there after a failed editor, so the person can send it as it is.
    await page.evaluate(attach(image, 'pixel.png', 'image/png'))
    await page.click(chat.attachments.edit)
    await page.until(failed)
    await page.click(en.catalog.common.back)
    await page.until(`!${failed} && ${attribute('placeholder', chat.attachments.captionPlaceholder)}`)
    await page.click(chat.attachments.cancel)
    await page.click(chat.attachments.discard)

    await page.evaluate(attach(`'%PDF-1.4'`, 'order.pdf', 'application/pdf'))
    await page.until(`${failed} && ${text(chat.pdf.preview.canSend)} && ${attribute('placeholder', chat.attachments.captionPlaceholder)}`)
    await page.click(chat.attachments.cancel)
    await page.click(chat.attachments.discard)

    await page.click(chat.file.openNamed.replace('{{name}}', 'exemplo.pdf'))
    await page.until(`!!document.querySelector('[data-slot="pdf-viewer"]') && ${failed}`)
    await page.click(chat.pdf.close)
    await page.until(`!${failed} && !!document.querySelector('textarea')`)
  } finally {
    await page.close()
    failing.stop(true)
  }
}, 60000)

test.skipIf(!chrome)('the image editor can be left while it loads', async () => {
  const { chat, common } = en.catalog
  const waiting = serveChat(output, { stuck: /\/assets\/attachment-image-editor-.*\.js/ })
  const page = await openChat('en', waiting.url.origin)
  const loading = text(chat.attachments.editorLoading)
  const back = `!${loading} && ${attribute('placeholder', chat.attachments.captionPlaceholder)} && document.activeElement?.textContent === ${JSON.stringify(chat.attachments.title)}`
  try {
    await page.openSession(chat.session.select)
    await page.evaluate(`(${buttonWith('Marina Costa')}.click(), true)`)
    await page.until(`!!document.querySelector('textarea')`)
    await page.until(attached(image, 'pixel.png', 'image/png'))

    await page.click(chat.attachments.edit)
    await page.until(loading)
    await page.click(common.back)
    await page.until(back)

    await page.click(chat.attachments.edit)
    await page.until(`${loading} && document.activeElement?.textContent === ${JSON.stringify(common.back)}`)
    // A click next to the button does not take Escape away, and a key held down does not also ask to discard the files.
    const at = await page.evaluate<{ x: number; y: number }>(`(({ x, y }) => ({ x, y: y - 100 }))(document.activeElement.getBoundingClientRect())`)
    for (const type of ['mousePressed', 'mouseReleased']) await page.command('Input.dispatchMouseEvent', { type, ...at, button: 'left', clickCount: 1 })
    expect(await page.evaluate(`document.activeElement?.textContent`)).not.toBe(common.back)
    const escape = (type: string, autoRepeat = false) => page.command('Input.dispatchKeyEvent', { type, autoRepeat, key: 'Escape', code: 'Escape', windowsVirtualKeyCode: 27 })
    await escape('keyDown')
    await page.until(back)
    await escape('keyDown', true)
    await escape('keyUp')
    expect(await page.evaluate(`!!document.querySelector('[role="dialog"]')`)).toBe(false)
    expect(await page.evaluate(text('pixel.png'))).toBe(true)
  } finally {
    await page.close()
    waiting.stop(true)
  }
}, 60000)

test.skipIf(!chrome).each([
  ['a PDF reader that cannot start does not blame the file', /\/assets\/pdf\.worker/],
  ['a damaged PDF is still called damaged', undefined],
] as const)('%s', async (_, broken) => {
  const { chat, layout } = en.catalog
  const origin = serveChat(output, { broken })
  const page = await openChat('en', origin.url.origin)
  const reader = text(layout.error.content)
  try {
    await page.openSession(chat.session.select)
    await page.evaluate(`(${buttonWith('Marina Costa')}.click(), true)`)
    await page.until(`!!document.querySelector('textarea')`)
    await page.until(attached(`'%PDF-1.4'`, 'order.pdf', 'application/pdf'))
    await page.until(`${broken ? reader : text(chat.pdf.preview.errors.load)} && ${text(chat.pdf.preview.canSend)}`)
    expect(await page.evaluate(broken ? text(chat.pdf.preview.errors.load) : reader)).toBe(false)
    await page.click(chat.attachments.cancel)
    await page.click(chat.attachments.discard)

    await page.click(chat.file.openNamed.replace('{{name}}', 'exemplo.pdf'))
    await page.until(`!!document.querySelector('[data-slot="pdf-viewer"]') && ${broken ? reader : text(chat.pdf.errors.open)}`)
    expect(await page.evaluate(broken ? text(chat.pdf.errors.open) : reader)).toBe(false)
  } finally {
    await page.close()
    origin.stop(true)
  }
}, 60000)

// What PDF.js uses and Safari 17.4 does not have.
const olderBrowser = `
  for (const type of [Map, WeakMap]) for (const name of ['getOrInsert', 'getOrInsertComputed']) delete type.prototype[name]
  for (const name of ['toHex', 'toBase64']) delete Uint8Array.prototype[name]
  delete Uint8Array.fromBase64; delete Math.sumPrecise; delete Promise.try; delete URL.parse;
  delete Response.prototype.bytes; delete Blob.prototype.bytes; delete ReadableStream.prototype.values; delete ReadableStream.prototype[Symbol.asyncIterator]
  for (const name of ['map', 'filter', 'take', 'drop', 'flatMap', 'reduce', 'toArray', 'forEach', 'some', 'every', 'find']) delete Iterator.prototype[name]
  delete globalThis.Iterator`
const onePage = '%PDF-1.4\\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\\n3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]/Contents 4 0 R>>endobj\\n4 0 obj<</Length 25>>stream\\n1 0 0 rg 0 0 200 200 re f\\nendstream endobj\\ntrailer<</Root 1 0 R>>'

test.skipIf(!chrome)('a browser that is too old for the PDF reader does not blame the file', async () => {
  const { chat, layout } = en.catalog
  const page = await openChat('en', server.url.origin, 'delete Promise.withResolvers')
  try {
    await page.openSession(chat.session.select)
    await page.evaluate(`(${buttonWith('Marina Costa')}.click(), true)`)
    await page.until(`!!document.querySelector('textarea')`)
    await page.until(attached(`'${onePage}'`, 'order.pdf', 'application/pdf'))
    await page.until(`${text(layout.error.content)} && ${text(chat.pdf.preview.canSend)}`)
    await page.click(chat.attachments.cancel)
    await page.click(chat.attachments.discard)
    await page.click(chat.file.openNamed.replace('{{name}}', 'exemplo.pdf'))
    await page.until(`!!document.querySelector('[data-slot="pdf-viewer"]') && ${text(layout.error.content)}`)
  } finally {
    await page.close()
  }
}, 60000)

test.skipIf(!chrome)('a PDF opens in a browser without the newest JavaScript', async () => {
  const { chat } = en.catalog
  const origin = serveChat(output, { workerStart: olderBrowser })
  const page = await openChat('en', origin.url.origin, olderBrowser)
  try {
    await page.openSession(chat.session.select)
    await page.evaluate(`(${buttonWith('Marina Costa')}.click(), true)`)
    await page.until(`!!document.querySelector('textarea')`)
    expect(await page.evaluate(`'getOrInsertComputed' in Map.prototype`)).toBe(false)
    await page.until(attached(`'${onePage}'`, 'order.pdf', 'application/pdf'))
    // The page is red once it is drawn.
    await page.until(`(() => {
      const canvas = document.querySelector('[data-slot="pdf-first-page-preview"] canvas')
      return canvas?.width > 0 && [...canvas.getContext('2d').getImageData(canvas.width / 2, canvas.height / 2, 1, 1).data].join() === '255,0,0,255' })()`)
  } finally {
    await page.close()
    origin.stop(true)
  }
}, 60000)
