import '../support/pt-br'
import { zodResolver } from '@hookform/resolvers/zod'
import { createRoot } from 'react-dom/client'
import { useForm } from 'react-hook-form'
import { z } from 'zod'
import { Form, FormControl, FormField, FormItem, FormMessage } from '../../src/components/ui/form'
import { activateLocale, t } from '../../src/i18n'
import es from '../../src/locales/es'

const schema = z.object({
  first: z.string().min(1, { error: () => t('account:profile.firstNameRequired') }),
  taken: z.string(),
  untouched: z.string().min(1, { error: () => t('account:profile.lastNameRequired') }),
})
const root = createRoot(document.getElementById('root')!)
let form: ReturnType<typeof useForm<z.infer<typeof schema>>>

function Fixture() {
  form = useForm({ resolver: zodResolver(schema), defaultValues: { first: '', taken: 'x', untouched: '' } })
  return (
    <Form {...form}>
      {(['first', 'taken', 'untouched'] as const).map((name) => (
        <FormField key={name} control={form.control} name={name} render={({ field }) => (
          <FormItem><FormControl><input {...field} /></FormControl><FormMessage /></FormItem>
        )} />
      ))}
    </Form>
  )
}
const messages = () => [...document.querySelectorAll('[data-slot="form-message"]')].map((item) => item.textContent).join('|')
const until = async (expected: string) => {
  for (let attempt = 0; attempt < 200; attempt++) {
    if (messages() === expected) return
    await new Promise((resolve) => setTimeout(resolve, 20))
  }
  throw new Error(`expected ${expected}, got ${messages()}`)
}

async function run() {
  root.render(<Fixture />)
  while (!document.querySelector('input')) await new Promise((resolve) => setTimeout(resolve, 20))
  // One error from the schema, one that only the server could know, and a field not checked yet.
  await form.trigger('first')
  form.setError('taken', { message: 'from the server' })
  await until('Informe seu nome.|from the server')
  activateLocale('es', es)
  await until('Ingresa tu nombre.|from the server')
  if (document.activeElement !== document.body) throw new Error('validation moved the focus')
  document.body.textContent = 'ok'
}
run().catch((error) => { document.body.textContent = `FAIL: ${error instanceof Error ? error.stack : String(error)}` })
