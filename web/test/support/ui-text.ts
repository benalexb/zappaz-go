import ts from 'typescript'

// Attributes and toast options that a person reads or hears.
const textNames = new Set([
  'alt', 'aria-description', 'aria-label', 'aria-placeholder', 'aria-roledescription',
  'aria-valuetext', 'description', 'label', 'placeholder', 'title', 'tooltip',
])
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
  const file = ts.createSourceFile(fileName, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX)
  const found: string[] = []
  const report = (node: ts.Node, texts: string[]) => {
    const line = file.getLineAndCharacterOfPosition(node.getStart()).line + 1
    for (const text of texts) if (hasWords(text)) found.push(`${line}: ${text.trim()}`)
  }
  const visitToast = (node: ts.Node) => {
    if (ts.isPropertyAssignment(node) && textNames.has(node.name.getText())) report(node, literals(node.initializer))
    ts.forEachChild(node, visitToast)
  }
  const visit = (node: ts.Node) => {
    if (ts.isJsxElement(node) && node.openingElement.tagName.getText() === 'style') return
    if (ts.isJsxText(node)) report(node, [node.text])
    if (ts.isJsxExpression(node) && !ts.isJsxAttribute(node.parent)) report(node, literals(node))
    if (ts.isJsxAttribute(node) && node.initializer && textNames.has(node.name.getText()))
      report(node, literals(node.initializer))
    if (ts.isCallExpression(node) && /^toast(\.|$)/.test(node.expression.getText())) {
      if (node.expression.getText() !== 'toast.dismiss') report(node, node.arguments.flatMap(literals))
      for (const argument of node.arguments) visitToast(argument)
    }
    ts.forEachChild(node, visit)
  }
  visit(file)
  return found
}
