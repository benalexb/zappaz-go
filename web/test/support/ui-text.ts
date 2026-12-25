import ts from 'typescript'

// Attributes that a person reads or hears.
const textNames = new Set([
  'alt', 'aria-description', 'aria-label', 'aria-placeholder', 'aria-roledescription',
  'aria-valuetext', 'description', 'label', 'placeholder', 'title', 'tooltip',
])
// Names that hold text in a constant or an object.
const textName = /(?:label|title|text|message|description|placeholder|tooltip|heading|caption|address|firstName|lastName|fileName)$/i
// Names such as '--normal-text' are CSS variables.
const isTextName = (name: string) => (textName.test(name) && !name.startsWith('--')) || name === 'name' || name === 'error'
// `label: 'nav.sessions'` is a catalog key, translated where it is rendered.
const isKey = (text: string) => /^(?:[a-z]+:)?[a-zA-Z]+(?:\.[a-zA-Z]+)+$/.test(text)
// `name: 'webhookId'` is a form field.
const isFieldName = (name: string, text: string) => name === 'name' && /^[a-z][a-zA-Z]*$/.test(text)
const zodChecks = new Set([
  'email', 'gt', 'gte', 'int', 'length', 'lt', 'lte', 'max', 'min', 'multipleOf', 'negative', 'nonempty',
  'nonnegative', 'nonoptional', 'number', 'positive', 'refine', 'regex', 'string', 'url', 'uuid',
])
// Setters such as setError and setAnnouncement hold text that is shown later.
const textSetter = /^set\w*(?:Announcement|Error|Label|Message|Notice|Title)$/
// A setter may hold the name of a problem, as in setError('tooLarge').
const isName = (text: string) => /^[a-z][a-zA-Z]*$/.test(text)
const hasWords = (text: string) => /\p{L}/u.test(text)

// Literals that can become the value of an expression. Arguments of a call, such as the key in
// t('key'), and the condition of a ternary are not among them.
function literals(node: ts.Node): string[] {
  if (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) return [node.text]
  if (ts.isTemplateExpression(node))
    return [node.head.text, ...node.templateSpans.flatMap((span) => [...literals(span.expression), span.literal.text])]
  if (ts.isConditionalExpression(node)) return [...literals(node.whenTrue), ...literals(node.whenFalse)]
  if (ts.isBinaryExpression(node)) {
    const operator = node.operatorToken.kind
    if (operator === ts.SyntaxKind.AmpersandAmpersandToken) return literals(node.right)
    if ([ts.SyntaxKind.BarBarToken, ts.SyntaxKind.QuestionQuestionToken, ts.SyntaxKind.PlusToken].includes(operator))
      return [...literals(node.left), ...literals(node.right)]
    return []
  }
  if (ts.isParenthesizedExpression(node) || ts.isAsExpression(node)) return literals(node.expression)
  if (ts.isJsxExpression(node) && node.expression) return literals(node.expression)
  return []
}

/** Text in a source file that should come from a catalog, as `line: text`. */
export function hardCodedText(fileName: string, source: string): string[] {
  const file = ts.createSourceFile(fileName, source, ts.ScriptTarget.Latest, true)
  const found: string[] = []
  const report = (node: ts.Node, texts: string[]) => {
    const line = file.getLineAndCharacterOfPosition(node.getStart()).line + 1
    for (const text of texts) if (hasWords(text)) found.push(`${line}: ${text.trim()}`)
  }
  // Local names of the `t` from '@/i18n', which translates once, when it is called.
  const translators = new Set<string>()
  for (const statement of file.statements) {
    if (!ts.isImportDeclaration(statement) || (statement.moduleSpecifier as ts.StringLiteral).text !== '@/i18n') continue
    const names = statement.importClause?.namedBindings
    if (names && ts.isNamedImports(names))
      for (const name of names.elements) if ((name.propertyName ?? name.name).text === 't') translators.add(name.name.text)
  }
  const inFunction = (node: ts.Node) => !!ts.findAncestor(node, ts.isFunctionLike)
  const visit = (node: ts.Node) => {
    if ((ts.isVariableDeclaration(node) || ts.isPropertyAssignment(node)) && node.initializer) {
      const name = node.name.getText().replace(/^['"]|['"]$/g, '')
      if (isTextName(name)) report(node, literals(node.initializer).filter((text) => !isKey(text) && !isFieldName(name, text)))
    }
    if (ts.isCallExpression(node) && ts.isPropertyAccessExpression(node.expression) && zodChecks.has(node.expression.name.text))
      report(node, node.arguments.flatMap(literals))
    if (ts.isCallExpression(node) && node.expression.getText() === 'errorText') report(node, node.arguments.flatMap(literals))
    if (ts.isCallExpression(node) && textSetter.test(node.expression.getText()))
      report(node, node.arguments.flatMap(literals).filter((text) => !isKey(text) && !isName(text)))
    if (ts.isCallExpression(node) && translators.has(node.expression.getText()) && !inFunction(node))
      report(node, [`${node.getText()} at module level`])
    if (ts.isJsxElement(node) && node.openingElement.tagName.getText() === 'style') return
    if (ts.isJsxText(node)) report(node, [node.text])
    if (ts.isJsxExpression(node) && !ts.isJsxAttribute(node.parent)) report(node, literals(node))
    if (ts.isJsxAttribute(node) && node.initializer && textNames.has(node.name.getText()))
      report(node, literals(node.initializer))
    if (ts.isCallExpression(node) && /^toast(\.|$)/.test(node.expression.getText()) && node.expression.getText() !== 'toast.dismiss')
      report(node, node.arguments.flatMap(literals))
    ts.forEachChild(node, visit)
  }
  visit(file)
  return found
}
