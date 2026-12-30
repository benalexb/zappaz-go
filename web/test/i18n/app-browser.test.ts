import { afterAll, beforeAll, expect, test } from 'bun:test'
import { readdir, rm } from 'node:fs/promises'
import { join } from 'node:path'
import { appFile, appUser as user, buildApp, csp } from '../support/app'
import { openBrowser } from '../support/browser'
import { chrome } from '../support/chrome'

let output = ''
let server: ReturnType<typeof Bun.serve>
let signedIn = false
// Paths of files that the server delays or refuses.
let slow: string | undefined
let broken: string | undefined
beforeAll(async () => {
  if (!chrome) return
  output = await buildApp()
  server = Bun.serve({
    port: 0,
    hostname: '127.0.0.1',
    async fetch(request) {
      const { pathname } = new URL(request.url)
      if (pathname === '/api/auth/sign-in/email') { signedIn = true; return Response.json({ redirect: false, user }) }
      if (pathname === '/api/auth/sign-out') { signedIn = false; return Response.json({ success: true }) }
      if (pathname.startsWith('/api/') && !signedIn) return Response.json({ message: 'expired' }, { status: 401 })
      if (pathname === '/api/auth/get-session') return Response.json({ session: {}, user })
      if (pathname === '/api/ai/connections') return Response.json({ status: 'success', data: [] })
      if (pathname === '/api/v1/session') return Response.json({ data: [], total: 0 })
      if (pathname.startsWith('/api/')) return new Response('not found', { status: 404 })
      if (pathname === broken) return new Response('gone', { status: 503 })
      if (pathname === slow) await Bun.sleep(1500)
      return new Response(await appFile(output, pathname), { headers: { 'Content-Security-Policy': csp } })
    },
  })
}, 60000)

afterAll(async () => {
  server?.stop(true)
  if (output) await rm(output, { recursive: true, force: true })
})

const signInTitle = { en: 'Sign in to your account', 'pt-BR': 'Faça login na sua conta', es: 'Inicia sesión en tu cuenta' }
type Locale = keyof typeof signInTitle

async function chunkOf(locale: Locale) {
  for (const name of await readdir(join(output, 'assets')))
    if (name.endsWith('.js') && (await Bun.file(join(output, 'assets', name)).text()).includes(signInTitle[locale])) return `/assets/${name}`
  throw new Error(`No chunk for ${locale}`)
}

// The file that starts with this name, such as the code of one page.
async function assetOf(name: string) {
  const file = (await readdir(join(output, 'assets'))).find((item) => item.startsWith(`${name}-`) && item.endsWith('.js'))
  if (!file) throw new Error(`No file for ${name}`)
  return `/assets/${file}`
}

const heading = (text: string) => `document.querySelector('h1')?.textContent === ${JSON.stringify(text)}`
const startFailed = `document.querySelector('[role="alert"]')?.checkVisibility() && document.body.innerText.trim() === 'Zappaz could not load. Check your connection and reload the page.'`
const visible = (text: string) => `document.body.innerText.includes(${JSON.stringify(text)})`
const click = (selector: string) => `(document.querySelector(${JSON.stringify(selector)}).click(), true)`
const fill = (name: string, value: string) => `(() => {
  const input = document.querySelector('input[name="${name}"]');
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, ${JSON.stringify(value)});
  input.dispatchEvent(new Event('input', { bubbles: true }));
  return true })()`

async function open(languages: string) {
  const browser = await openBrowser()
  await browser.command('Page.enable')
  await browser.command('Page.addScriptToEvaluateOnNewDocument', { source: `
    window.violations = [];
    addEventListener('securitypolicyviolation', (event) => window.violations.push(event.violatedDirective + ' ' + event.blockedURI))` })
  await browser.command('Emulation.setUserAgentOverride', { userAgent: 'zappaz-test Chrome', acceptLanguage: languages })
  const goto = async (path: string) => { await browser.command('Page.navigate', { url: `${server.url.origin}${path}` }) }
  // Opens the picker and chooses, as a person does with a mouse.
  const choose = async (name: string) => {
    await browser.until(`!!document.querySelector('[data-slot="select-trigger"]')`)
    await browser.evaluate(`(document.querySelector('[data-slot="select-trigger"]').dispatchEvent(new PointerEvent('pointerdown', { button: 0, pointerType: 'mouse', bubbles: true })), true)`)
    await browser.until(`document.querySelectorAll('[role="option"]').length === 3`)
    await browser.evaluate(`([...document.querySelectorAll('[role="option"]')].find((option) => option.textContent === ${JSON.stringify(name)}).click(), true)`)
    await browser.until(`!document.querySelector('[role="option"]')`)
  }
  const pick = async (name: string) => {
    await choose(name)
    await browser.until(`document.querySelector('[data-slot="select-trigger"]').textContent === ${JSON.stringify(name)}`)
  }
  return { ...browser, goto, choose, pick }
}

test.skipIf(!chrome).each([
  ['es-MX,es,en', 'es'], ['pt-PT,en', 'pt-BR'], ['en-GB,pt-BR', 'en'], ['fr-FR,ja', 'en'],
] as const)('a browser that prefers %s opens in %s, with no other language first', async (languages, locale) => {
  signedIn = false
  const page = await open(languages)
  try {
    await page.command('Page.addScriptToEvaluateOnNewDocument', { source: `
      window.titles = new Set();
      new MutationObserver(() => { const h1 = document.querySelector('h1'); if (h1) window.titles.add(h1.textContent) })
        .observe(document, { childList: true, subtree: true, characterData: true })` })
    await page.goto('/sign-in')
    await page.until(heading(signInTitle[locale as Locale]))
    expect(await page.evaluate('[...window.titles]')).toEqual([signInTitle[locale as Locale]])
    expect(await page.evaluate('document.documentElement.lang')).toBe(locale)
    expect(await page.evaluate(`localStorage.getItem('zappaz-locale')`)).toBeNull()
    // Only the active catalog is downloaded.
    const scripts = await page.evaluate<string>(`Promise.all(performance.getEntriesByType('resource').filter((entry) => entry.name.endsWith('.js')).map(async (entry) => (await fetch(entry.name)).text())).then((texts) => texts.join(''))`)
    for (const [id, title] of Object.entries(signInTitle)) expect({ id, loaded: scripts.includes(title) }).toEqual({ id, loaded: id === locale })
  } finally { await page.close() }
}, 60000)

test.skipIf(!chrome)('the choice changes the page in place and survives a reload, signing in and signing out', async () => {
  signedIn = false
  const page = await open('pt-BR')
  try {
    await page.goto('/sign-in')
    await page.until(heading(signInTitle['pt-BR']))
    await page.evaluate(`(window.sameDocument = true)`)
    await page.evaluate(fill('email', 'maria@example.com'))
    await page.evaluate(`(document.querySelector('form').requestSubmit(), true)`)
    await page.until(visible('A senha é obrigatória.'))

    await page.pick('Español')
    await page.until(heading(signInTitle.es))
    // The error on screen changes too, and the typed email stays.
    await page.until(visible('La contraseña es obligatoria.'))
    expect(await page.evaluate(visible('A senha é obrigatória.'))).toBe(false)
    expect(await page.evaluate(`document.querySelector('input[name="email"]').value`)).toBe('maria@example.com')
    expect(await page.evaluate('window.sameDocument')).toBe(true)
    expect(await page.evaluate('document.documentElement.lang')).toBe('es')

    await page.command('Page.reload')
    await page.until(`!window.sameDocument && ${heading(signInTitle.es)}`)
    await page.evaluate(fill('email', 'maria@example.com'))
    await page.evaluate(fill('password', 'password1'))
    await page.evaluate(`(document.querySelector('form').requestSubmit(), true)`)
    await page.until(`!!document.querySelector('a[aria-label="Mi cuenta"]')`)

    await page.evaluate(click('button[aria-label="Cerrar sesión"]'))
    await page.until(`location.pathname === '/sign-in' && ${heading(signInTitle.es)}`)
    expect(await page.evaluate(`localStorage.getItem('zappaz-locale')`)).toBe('es')
  } finally { await page.close() }
}, 60000)

test.skipIf(!chrome)('account settings and the sidebar follow the language and keep drafts', async () => {
  signedIn = true
  const page = await open('pt-BR')
  const expected = {
    'Português (Brasil)': { title: 'Minha conta', nav: 'Sessões,Chat,Uso,Logs,Minha conta,Chaves de API,Usuários,Documentação,MCP', theme: 'Padrão', mode: 'Claro', country: 'Alemanha', show: 'Mostrar senha', error: 'Informe seu nome.' },
    English: { title: 'My account', nav: 'Sessions,Chat,Usage,Logs,My account,API keys,Users,Documentation,MCP', theme: 'Default', mode: 'Light', country: 'Germany', show: 'Show password', error: 'Enter your first name.' },
    Español: { title: 'Mi cuenta', nav: 'Sesiones,Chat,Uso,Registros,Mi cuenta,Claves de API,Usuarios,Documentación,MCP', theme: 'Predeterminado', mode: 'Claro', country: 'Alemania', show: 'Mostrar contraseña', error: 'Ingresa tu nombre.' },
  }
  try {
    await page.goto('/account')
    await page.until(`${heading('Minha conta')} && !!document.querySelector('a[aria-label="Usuários"]')`)
    await page.evaluate(fill('lastName', 'Rascunho'))
    await page.evaluate(fill('firstName', ''))
    await page.evaluate(`(document.querySelector('input[name="firstName"]').closest('form').requestSubmit(), true)`)
    for (const name of ['English', 'Español', 'Português (Brasil)'] as const) {
      await page.pick(name)
      const { title, nav, theme, mode, country, show, error } = expected[name]
      await page.until(`${heading(title)} && ${visible(error)}`)
      expect(await page.evaluate(`[...document.querySelectorAll('[data-slot="sidebar"] ul a')].map((link) => link.getAttribute('aria-label')).filter((label) => !label.startsWith('Zappaz')).join()`)).toBe(nav)
      expect(await page.evaluate(`document.querySelector('button[aria-haspopup="dialog"]').textContent`)).toBe(theme)
      expect(await page.evaluate(`document.querySelector('fieldset button[aria-pressed]').textContent`)).toBe(mode)
      expect(await page.evaluate(`document.querySelector('select option[value="DE"]').textContent`)).toBe(`${country} +49`)
      expect(await page.evaluate(`!!document.querySelector('button[aria-label="${show}"]')`)).toBe(true)
      expect(await page.evaluate(`document.querySelector('input[name="lastName"]').value`)).toBe('Rascunho')
      expect(await page.evaluate(`document.querySelectorAll('[data-slot="form-message"]').length`)).toBe(1)
    }
    // Zod tries eval when a schema module runs before configure-zod.ts.
    expect(await page.evaluate('window.violations')).toEqual([])
  } finally { await page.close() }
}, 60000)

test.skipIf(!chrome)('blocked storage is reported, and the language still changes', async () => {
  signedIn = false
  const page = await open('en')
  try {
    await page.command('Page.addScriptToEvaluateOnNewDocument', { source: `
      const get = Storage.prototype.getItem, set = Storage.prototype.setItem;
      Storage.prototype.getItem = function (key) { if (key === 'zappaz-locale') throw new Error('blocked'); return get.call(this, key) };
      Storage.prototype.setItem = function (key, value) { if (key === 'zappaz-locale') throw new Error('blocked'); return set.call(this, key, value) }` })
    await page.goto('/sign-in')
    await page.until(heading(signInTitle.en))
    await page.until(visible('The browser did not allow reading your language preference.'))
    await page.pick('Español')
    await page.until(heading(signInTitle.es))
    await page.until(visible('Idioma aplicado, pero el navegador no permitió guardar la preferencia.'))
  } finally { await page.close() }
}, 60000)

test.skipIf(!chrome)('a language that fails to load keeps the current one and says so', async () => {
  signedIn = false
  const page = await open('en')
  try {
    await page.goto('/sign-in')
    await page.until(heading(signInTitle.en))
    await page.command('Network.enable')
    await page.command('Network.emulateNetworkConditions', { offline: true, latency: 0, downloadThroughput: 0, uploadThroughput: 0 })
    await page.choose('Español')
    await page.until(visible('Could not load the language. Try again.'))
    expect(await page.evaluate(heading(signInTitle.en))).toBe(true)
    expect(await page.evaluate(`localStorage.getItem('zappaz-locale')`)).toBeNull()
    expect(await page.evaluate(`document.querySelector('[data-slot="select-trigger"]').textContent`)).toBe('English')
  } finally { await page.close() }
}, 60000)

test.skipIf(!chrome).each([['Português (Brasil)', 'pt-BR'], ['English', 'en']] as const)('choosing %s replaces a slower choice made before it', async (name, locale) => {
  signedIn = false
  slow = await chunkOf('es')
  const page = await open('en')
  const trigger = `document.querySelector('[data-slot="select-trigger"]')`
  try {
    await page.goto('/sign-in')
    await page.until(heading(signInTitle.en))
    await page.choose('Español')
    // The choice shows at once, while the text waits for the download.
    expect(await page.evaluate(`[${trigger}.textContent, ${trigger}.ariaBusy, ${heading(signInTitle.en)}]`)).toEqual(['Español', 'true', true])
    await page.pick(name)
    await page.until(`${heading(signInTitle[locale])} && ${trigger}.ariaBusy === 'false'`)
    // Let the slow one arrive and do its damage, if it can.
    await page.until(`performance.getEntriesByType('resource').some((entry) => entry.name.endsWith('${slow}'))`)
    await Bun.sleep(300)
    expect(await page.evaluate(`[document.querySelector('h1').textContent, ${trigger}.textContent, document.documentElement.lang, localStorage.getItem('zappaz-locale')]`)).toEqual([signInTitle[locale], name, locale, locale])
  } finally {
    slow = undefined
    await page.close()
  }
}, 60000)

test.skipIf(!chrome)('a language that cannot load at startup leaves a message, not a blank page', async () => {
  broken = await chunkOf('en')
  const page = await open('en')
  try {
    await page.goto('/sign-in')
    await page.until(startFailed)
  } finally {
    broken = undefined
    await page.close()
  }
}, 60000)

test.skipIf(!chrome)('a page that cannot load says so, and the rest of the app goes on', async () => {
  signedIn = true
  broken = await assetOf('settings-page')
  const failed = visible('This content could not be loaded. Check your connection and reload the page.')
  const page = await open('en')
  try {
    await page.goto('/sessions')
    await page.until(`!!document.querySelector('a[href="/account"]')`)
    await page.evaluate(click('a[href="/account"]'))
    await page.until(failed)
    expect(await page.evaluate(`document.querySelectorAll('main [role="alert"]').length`)).toBe(1)
    await page.evaluate(click('a[href="/api-keys"]'))
    await page.until(`location.pathname === '/api-keys' && !!document.querySelector('main h1') && !${failed}`)
    await page.evaluate(click('a[href="/account"]'))
    await page.until(failed)
    broken = undefined
    await page.evaluate(click('main [role="alert"] button'))
    await page.until(`location.pathname === '/account' && !!document.querySelector('main h1') && !${failed}`)
    // WebKit would keep the failure of a preloaded file, and this reload would not help there.
    expect(await page.evaluate(`document.querySelectorAll('link[rel="modulepreload"]').length`)).toBe(0)
  } finally {
    broken = undefined
    await page.close()
  }
}, 60000)

test.skipIf(!chrome)('an app that cannot start leaves a message and a way to reload', async () => {
  signedIn = false
  broken = (await Bun.file(join(output, 'index.html')).text()).match(/type="module"[^>]* src="([^"]+)"/)?.[1]
  expect(broken).toBeDefined()
  const page = await open('en')
  try {
    await page.goto('/sign-in')
    await page.until(startFailed)
    // Safari reports a failed module like this. A failed preload does not stop the app.
    const shownAfter = (event: string) => page.evaluate(`(() => {
      const message = document.getElementById('load-error')
      message.hidden = true
      ${event}
      return !message.hidden })()`)
    expect(await shownAfter(`document.head.appendChild(document.createElement('link')).dispatchEvent(new Event('error'))`)).toBe(false)
    expect(await shownAfter(`dispatchEvent(new Event('unhandledrejection'))`)).toBe(true)
    broken = undefined
    await page.evaluate(click('[role="alert"] a'))
    await page.until(heading(signInTitle.en))
    expect(await page.evaluate(`document.querySelector('#load-error')`)).toBeNull()
  } finally {
    broken = undefined
    await page.close()
  }
}, 60000)

test.skipIf(!chrome)('Portuguese keeps the wording it had before the catalogs', async () => {
  signedIn = false
  const page = await open('pt-BR')
  const texts = `[...document.querySelectorAll('h1, h2, p, label, legend, button, input, main a')]
    .flatMap((item) => [item.placeholder, item.getAttribute('aria-label'), item.children.length && !item.matches('button') ? '' : item.textContent])
    .map((text) => text?.trim()).filter(Boolean)`
  const words = async () => [...new Set(await page.evaluate<string[]>(texts))]
  try {
    await page.goto('/sign-in')
    await page.until(heading(signInTitle['pt-BR']))
    expect(await page.evaluate('document.body.innerText')).toContain('Insira seu email abaixo para fazer login na sua conta')
    expect(await words()).toEqual([
      'Faça login na sua conta', 'Email', 'name@example.com', 'Senha', 'Digite sua senha', 'Mostrar senha', 'Entrar',
      'Idioma', 'Português (Brasil)',
    ])
    await page.goto('/nowhere')
    await page.until(heading('Página não encontrada'))
    expect(await page.evaluate('document.body.innerText')).toContain('Voltar para o início')
    signedIn = true
    await page.goto('/account')
    await page.until(`${heading('Minha conta')} && ${visible('Nenhum provedor de IA conectado.')}`)
    expect(await words()).toEqual([
      'Recolher menu', 'Ativar tema escuro', 'Claro', 'Deslogar', 'Minha conta',
      'Gerencie seus dados pessoais, a aparência e a segurança da sua conta.',
      'Dados pessoais', 'Mantenha suas informações de contato atualizadas.', 'Nome', 'Sobrenome', 'Email', 'Telefone',
      'Salvar alterações', 'Aparência', 'Personalize o visual. Suas escolhas ficam salvas neste navegador.',
      'Modo de exibição', 'Escuro', 'Sistema', 'Tema', 'Selecionar tema: Padrão', 'Padrão',
      'Idioma', 'Escolha o idioma da interface. Sua escolha fica salva neste navegador.', 'Português (Brasil)',
      'Provedores de IA', 'Conecte um provedor de IA com a sua própria chave de API. A tradução no chat e a transcrição das mensagens de voz vão usá-lo.',
      'Conectar com o OpenRouter', 'Adicionar provedor',
      'Com o OpenRouter, você não precisa copiar uma chave: na página do OpenRouter, você autoriza o Zappaz a ter uma. Quando ele é o escolhido para a tradução, o texto das mensagens a traduzir é enviado a ele. Quando é o escolhido para as mensagens de voz, as gravações que você transcreve são enviadas a ele, também quando um agente com a sua chave de API ou um app conectado pede. O OpenRouter repassa tudo à empresa que opera o modelo e é quem cobra de você. O Zappaz não mede nem limita o seu gasto.',
      'Nenhum provedor de IA conectado.',
      'Alterar senha', 'Confirme sua senha atual e escolha uma nova com pelo menos 8 caracteres.',
      'Senha atual', 'Mostrar senha', 'Nova senha', 'Confirmar nova senha',
    ])
  } finally { await page.close() }
}, 60000)
