import '../support/pt-br'
import { zodResolver } from '@hookform/resolvers/zod'
import { useState } from 'react'
import { createRoot } from 'react-dom/client'
import { useForm } from 'react-hook-form'
import { z } from 'zod'
import { Form, FormControl, FormField, FormItem, FormMessage } from '../../src/components/ui/form'
import { useErrorText } from '../../src/hooks/use-error-text'
import { useServerIssues } from '../../src/hooks/use-server-issues'
import { activateLocale, t } from '../../src/i18n'
import { ApiError } from '../../src/lib/api-error'
import es from '../../src/locales/es'

const schema = z.object({
  url: z.string().min(1, { error: () => t('account:profile.firstNameRequired') }),
  signatureName: z.string(),
  headers: z.array(z.object({ name: z.string() })),
  untouched: z.string(),
})
const fields = ['url', 'signatureName', 'headers', 'untouched'] as const
const rejected = (...paths: string[]) =>
  new ApiError('Request failed', 400, { error: { code: 'VALIDATION_ERROR', message: 'Invalid request', issues: paths.map((path) => ({ path })) } })
const root = createRoot(document.getElementById('root')!)
let form: ReturnType<typeof useForm<z.infer<typeof schema>>>
let setError: (error: unknown) => void

function Fixture({ initial }: { initial: unknown }) {
  const [error, set] = useState(initial)
  setError = set
  const errorText = useErrorText()
  form = useForm({ resolver: zodResolver(schema), defaultValues: { url: 'x', signatureName: '', headers: [], untouched: '' } })
  useServerIssues(form, error)
  return (
    <Form {...form}>
      <p role="alert">{error ? errorText(error, 'fallback') : ''}</p>
      {fields.map((name) => (
        <FormField key={name} control={form.control} name={name} render={() => (
          <FormItem data-field={name}><FormControl><input /></FormControl><FormMessage /></FormItem>
        )} />
      ))}
    </Form>
  )
}
const messages = () =>
  [document.querySelector('[role="alert"]'), ...fields.map((name) => document.querySelector(`[data-field="${name}"] [data-slot="form-message"]`))]
    .map((item) => item?.textContent ?? '').join('|')
const pause = (time: number) => new Promise((resolve) => setTimeout(resolve, time))
const until = async (expected: string) => {
  for (let attempt = 0; attempt < 200; attempt++) {
    if (messages() === expected) return
    await pause(20)
  }
  throw new Error(`expected ${expected}, got ${messages()}`)
}
const general = 'Alguns dados não foram aceitos. Confira e tente novamente.'
const field = 'O servidor não aceitou este valor.'
const generalEs = 'Algunos datos no fueron aceptados. Revísalos e inténtalo de nuevo.'
const fieldEs = 'El servidor no aceptó este valor.'

async function run() {
  // The mutation may still hold the failure of a form that was closed.
  root.render(<Fixture initial={rejected('url')} />)
  await until(`${general}||||`)
  await pause(100)
  await until(`${general}||||`)

  setError(rejected('url', 'config.signatureName', 'headers.untouched', 'unknown'))
  await until(`${general}|${field}|${field}|${field}|`)
  activateLocale('es', es)
  await until(`${generalEs}|${fieldEs}|${fieldEs}|${fieldEs}|`)

  // The next attempt clears the marks, and a failure that is not about a field adds none.
  await form.handleSubmit(() => setError(new Error('offline')))()
  await until('fallback||||')
  // The same field can be rejected twice.
  setError(rejected('url'))
  await until(`${generalEs}|${fieldEs}|||`)
  document.body.textContent = 'ok'
}
run().catch((error) => { document.body.textContent = `FAIL: ${error instanceof Error ? error.stack : String(error)}` })
