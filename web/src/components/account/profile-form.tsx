import { zodResolver } from '@hookform/resolvers/zod'
import { useAtomValue } from 'jotai'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import type { z } from 'zod'
import { updateUserAtom } from '@/atoms/auth'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { PhoneInput } from '@/components/ui/phone-input/phone-input'
import { Spinner } from '@/components/ui/spinner'
import type { User } from '@/services/types'
import { profileSchema } from './form-schemas'

type ProfileValues = z.infer<typeof profileSchema>

export default function ProfileForm({ user }: { user: User }) {
  const { t } = useTranslation('account')
  const { mutateAsync, isPending } = useAtomValue(updateUserAtom)
  const form = useForm<ProfileValues>({
    resolver: zodResolver(profileSchema),
    defaultValues: {
      firstName: user.firstName,
      lastName: user.lastName,
      email: user.email,
      phone: user.phone ? `+${user.phone}` : '',
    },
  })

  async function onSubmit(values: ProfileValues) {
    try {
      await mutateAsync(values)
      form.reset(values)
    } catch {
      // The atom shows the error; keep the values so the user can retry.
    }
  }

  return (
    <Form {...form}>
      <form onSubmit={form.handleSubmit(onSubmit)} className="space-y-6">
        <fieldset disabled={isPending} className="grid min-w-0 gap-4 sm:grid-cols-2">
          <legend className="sr-only">{t('profile.title')}</legend>
          <FormField
            control={form.control}
            name="firstName"
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('profile.firstName')}</FormLabel>
                <FormControl>
                  <Input autoComplete="given-name" {...field} />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name="lastName"
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('profile.lastName')}</FormLabel>
                <FormControl>
                  <Input autoComplete="family-name" {...field} />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name="email"
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('profile.email')}</FormLabel>
                <FormControl>
                  <Input type="email" autoComplete="email" {...field} />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name="phone"
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('profile.phone')}</FormLabel>
                <FormControl>
                  <PhoneInput autoComplete="tel" defaultCountry="BR" {...field} />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
        </fieldset>
        <Button type="submit" disabled={isPending || !form.formState.isDirty}>
          {isPending && <Spinner aria-hidden="true" />}
          {isPending ? t('profile.saving') : t('profile.save')}
        </Button>
      </form>
    </Form>
  )
}
