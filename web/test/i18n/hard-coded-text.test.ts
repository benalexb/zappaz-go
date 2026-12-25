import { expect, test } from 'bun:test'
import biome from '../../biome.json'
import { hardCodedText } from '../support/ui-text'

// Biome's noJsxLiterals covers JSX text in the converted folders. This test adds what Biome does
// not check there (attributes, constants, toasts, Zod messages, `t` at module level), and covers src/components/ui,
// which Biome skips.
const converted = biome.overrides.find((override) => 'style' in override.linter.rules)?.includes ?? []
const convertedModules = [
  ...['api-keys', 'appearance', 'auth', 'locale', 'message', 'realtime-logs', 'session', 'users', 'webhook'].map((name) => `src/atoms/${name}.ts`),
  'src/i18n/start.ts', 'src/lib/api-client.ts', 'src/lib/auth-client.ts', 'src/services/message.ts',
  'src/hooks/use-error-text.ts', 'src/hooks/use-server-issues.ts', 'src/lib/error-text.ts',
  'src/lib/chat/message-text.ts', 'src/components/chat/messages/message-notice.tsx', 'src/components/chat/messages/message-group-invite.tsx',
]
// Primitives that still wait for their screens. Remove a file from here when you convert it.
const pending = [
  'audio-player.tsx', 'carousel.tsx', 'volume-control.tsx', 'waveform.tsx',
  'youtube-video-player.tsx',
].map((name) => `src/components/ui/${name}`)

const files = (patterns: string[]) => {
  const found = new Set<string>()
  for (const pattern of patterns) {
    const matches = [...new Bun.Glob(pattern).scanSync('.')].filter((path) => /(?<!\.d)\.tsx?$/.test(path))
    if (matches.length === 0) throw new Error(`No source files match ${pattern}`)
    for (const path of matches) found.add(path)
  }
  return [...found].sort()
}
const scan = async (path: string) =>
  hardCodedText(path, await Bun.file(path).text()).map((text) => `${path}:${text}`)

test('converted screens take all their text from the catalogs', async () => {
  expect(converted.length).toBeGreaterThan(0)
  expect((await Promise.all(files([...converted, ...convertedModules]).map(scan))).flat()).toEqual([])
})

test('ui primitives take their text from the catalogs, except the pending ones', async () => {
  const primitives = files(['src/components/ui/**/*.tsx'])
  expect((await Promise.all(primitives.filter((path) => !pending.includes(path)).map(scan))).flat()).toEqual([])
  for (const path of pending) expect({ path, texts: (await scan(path)).length }).not.toEqual({ path, texts: 0 })
})

test('the scan finds text in every place a screen can put it', () => {
  const source = `
    <p title="Título" aria-label={open ? 'Fechar' : t('open')} alt={\`Foto de \${name}\`} className="flex">
      Olá {busy ? 'Salvando' : t('save')} {name || 'Sem nome'} {' '} · {kind === 'image' && <b />}
    </p>;
    toast.error(error.message || 'Falhou'); toast('Nova', { id: 'x', action: { label: 'Atualizar' } }); toast.dismiss('x')`
  expect(hardCodedText('x.tsx', source).map((text) => text.replace(/^\d+: /, ''))).toEqual([
    'Título', 'Fechar', 'Foto de', 'Olá', 'Salvando', 'Sem nome', 'Falhou', 'Nova', 'Atualizar',
  ])
})

test('the scan finds text that is held in a constant or a schema', () => {
  const source = `
    import { t as translate } from '@/i18n'
    const nav = [{ title: 'Uso', url: '/use' }, { label: 'nav.usage', id: 'usage', name: 'webhookId' }, { name: 'Sem nome', caption: 'Foto', fileName: 'zappaz-teste.txt' }]
    const docsLabel = translate('layout:nav.docs')
    const schema = z.object({ kind: z.literal('text'), name: z.string().min(1, 'Informe seu nome.').max(9, { error: () => translate('tooLong') }) })
      .refine(check, { path: ['name'], message: 'Não coincidem.' })
    function Toggle() { const label = dark ? 'Claro' : translate('theme.dark'); return errorText(error, 'Erro') }`
  expect(hardCodedText('x.tsx', source).map((text) => text.replace(/^\d+: /, ''))).toEqual([
    'Uso', 'Sem nome', 'Foto', 'zappaz-teste.txt', "translate('layout:nav.docs') at module level", 'Informe seu nome.', 'Não coincidem.', 'Claro', 'Erro',
  ])
})
