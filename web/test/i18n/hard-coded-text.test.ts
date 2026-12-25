import { expect, test } from 'bun:test'
import biome from '../../biome.json'
import { hardCodedText } from '../support/ui-text'

// Biome's noJsxLiterals covers JSX text in the converted folders. This test adds what Biome does
// not check there (attributes, strings in expressions, toasts), and covers src/components/ui,
// which Biome skips.
const converted = biome.overrides.find((override) => 'style' in override.linter.rules)?.includes ?? []
const convertedModules = ['src/atoms/appearance.ts', 'src/atoms/auth.ts', 'src/atoms/locale.ts', 'src/i18n/*.ts']
// Primitives that still wait for their screens. Remove a file from here when you convert it.
const pending = [
  'CopyButton.tsx', 'audio-player.tsx', 'carousel.tsx', 'dialog.tsx', 'inputPhone.tsx',
  'multiselect.tsx', 'pagination.tsx', 'volume-control.tsx', 'waveform.tsx', 'youtube-video-player.tsx',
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
