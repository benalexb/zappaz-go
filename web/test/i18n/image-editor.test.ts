import { expect, test } from 'bun:test'
import { defaultLabels } from '@image-ultra/react'
import es from '../../src/locales/es/image-editor'
import ptBR from '../../src/locales/pt-BR/image-editor'

type Tree = { [key: string]: string | Tree }
// `key {placeholder}` for each text. The package is English, so a missing label would show in English.
const labels = (tree: Tree, prefix = ''): string[] => Object.entries(tree).flatMap(([key, value]) =>
  typeof value === 'string' ? [`${prefix}${key} ${(value.match(/\{\w+\}/g) ?? []).sort().join('')}`] : labels(value, `${prefix}${key}.`)).sort()

test.each([['pt-BR', ptBR], ['es', es]] as [string, Tree][])('the image editor has every label in %s, with its placeholders', (_, tree) => {
  expect(labels(tree)).toEqual(labels(defaultLabels as unknown as Tree))
})
