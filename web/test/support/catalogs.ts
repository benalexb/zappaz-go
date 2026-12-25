type Tree = { [key: string]: string | Tree }

const plural = /_(zero|one|two|few|many|other)$/

function flatten(tree: Tree, prefix = ''): [string, string][] {
  return Object.entries(tree).flatMap(([key, value]) =>
    typeof value === 'string' ? [[`${prefix}${key}`, value] as [string, string]] : flatten(value, `${prefix}${key}.`))
}
const variables = (text: string) =>
  [...new Set([...text.matchAll(/\{\{\s*([\w.]+)/g)].map((match) => match[1]))].sort().join(',')
const tags = (text: string) => [...text.matchAll(/<\/?[\w]+\s*\/?>/g)].map((match) => match[0]).sort().join('')

/**
 * Differences between a catalog and the English one. `_many` is optional: Spanish and Portuguese
 * have it for millions, and i18next uses `_other` without it.
 */
export function catalogProblems(english: Tree, other: Tree): string[] {
  const expected = new Map(flatten(english))
  const actual = new Map(flatten(other))
  const problems: string[] = []
  for (const [key, text] of actual) {
    if (!text.trim()) problems.push(`${key}: empty`)
    const source = expected.get(key) ?? (key.endsWith('_many') ? expected.get(key.replace(plural, '_other')) : undefined)
    if (source === undefined) problems.push(`${key}: not in English`)
    // "One message" or "No messages" may leave the number out.
    else if (variables(source) !== variables(text) && !/_(zero|one)$/.test(key)) problems.push(`${key}: other variables`)
    else if (tags(source) !== tags(text)) problems.push(`${key}: other tags`)
  }
  for (const key of expected.keys()) if (!actual.has(key) && !key.endsWith('_many')) problems.push(`${key}: missing`)
  for (const key of new Set([...actual.keys()].filter((name) => plural.test(name)).map((name) => name.replace(plural, ''))))
    for (const form of ['one', 'other']) if (!actual.has(`${key}_${form}`)) problems.push(`${key}: no _${form}`)
  return problems
}
