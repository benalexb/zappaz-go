import { expect, test } from 'bun:test'
import { hardCodedText } from '../support/ui-text'

// Biome's noJsxLiterals covers JSX text. This test adds what Biome does not check (attributes, constants, toasts,
// state setters, Zod messages, `t` at module level), and covers src/components/ui, which Biome skips.
const notInterfaceText = [
  'src/locales/', // The catalogs.
  'src/i18n/locales.ts', // The name of each language, in that language.
  'src/lib/appearance.ts', // What is wrong in themes.json, for developers.
]
const files = [...new Bun.Glob('{src,shared}/**/*.{ts,tsx}').scanSync('.')]
  .filter((path) => !notInterfaceText.some((prefix) => path.startsWith(prefix)) && !path.endsWith('.d.ts'))
const scan = async (path: string) =>
  hardCodedText(path, await Bun.file(path).text()).map((text) => `${path}:${text}`)

test('the interface takes all its text from the catalogs', async () => {
  expect(files.length).toBeGreaterThan(0)
  expect((await Promise.all(files.map(scan))).flat()).toEqual([])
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

test('the scan finds text that is put in state', () => {
  const source = `
    function Search() { setNotice('Nenhum resultado'); setError(busy ? 'search.busy' : 'Falhou'); setLoadError('tooLarge'); setStatus('idle'); setLoadError(null) }`
  expect(hardCodedText('x.tsx', source).map((text) => text.replace(/^\d+: /, ''))).toEqual(['Nenhum resultado', 'Falhou'])
})
