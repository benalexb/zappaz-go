import { zodResolver } from '@hookform/resolvers/zod'
import { useAtom } from 'jotai'
import { Loader2Icon } from 'lucide-react'
import { useEffect } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { createManagedUserAtom, updateManagedUserAtom } from '@/atoms/users'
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
import { PasswordInput } from '@/components/ui/password-input'
import { PhoneInput } from '@/components/ui/phone-input/phone-input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { t } from '@/i18n'
import type { User } from '@/services/types'

type ManagedUserFormMode = 'create' | 'edit'

interface ManagedUserFormProps {
  mode: ManagedUserFormMode
  onSuccess: () => void
  user?: User | null
}

function createUserSchema(mode: ManagedUserFormMode) {
  const phone = z.string().regex(/^\+?\d{7,15}$/, { error: () => t('users:form.phoneInvalid') })
  const newPassword = z
    .string()
    .min(8, { error: () => t('users:form.passwordTooShort') })
    .max(128, { error: () => t('common:tooLong', { max: 128 }) })
  const password =
    mode === 'create' ? newPassword : z.union([z.literal(''), newPassword]).optional()
  const confirmPassword =
    mode === 'create'
      ? z.string().min(1, { error: () => t('users:form.confirmRequired') })
      : z.string().optional()

  return z
    .object({
      firstName: z
        .string()
        .trim()
        .min(1, { error: () => t('users:form.firstNameRequired') })
        .max(100, { error: () => t('common:tooLong', { max: 100 }) }),
      lastName: z
        .string()
        .trim()
        .min(1, { error: () => t('users:form.lastNameRequired') })
        .max(100, { error: () => t('common:tooLong', { max: 100 }) }),
      email: z.email({ error: () => t('users:form.emailInvalid') }),
      phone: z.union([z.literal(''), phone]),
      password,
      confirmPassword,
      role: z.enum(['ADMIN', 'USER']),
    })
    .refine(
      (data) => {
        if (!data.password && !data.confirmPassword) return true
        return data.password === data.confirmPassword
      },
      {
        error: () => t('users:form.mismatch'),
        path: ['confirmPassword'],
      },
    )
}

type ManagedUserFormValues = z.infer<ReturnType<typeof createUserSchema>>

export default function ManagedUserForm({ mode, onSuccess, user }: ManagedUserFormProps) {
  const { t } = useTranslation('users')
  const [{ mutateAsync: createUser, isPending: isCreating }] = useAtom(createManagedUserAtom)
  const [{ mutateAsync: updateUser, isPending: isUpdating }] = useAtom(updateManagedUserAtom)
  const isPending = isCreating || isUpdating

  const form = useForm<ManagedUserFormValues>({
    resolver: zodResolver(createUserSchema(mode)),
    defaultValues: {
      firstName: '',
      lastName: '',
      email: '',
      phone: '',
      password: '',
      confirmPassword: '',
      role: 'USER',
    },
  })

  useEffect(() => {
    form.reset({
      firstName: user?.firstName ?? '',
      lastName: user?.lastName ?? '',
      email: user?.email ?? '',
      phone: user?.phone ? `+${user.phone}` : '',
      password: '',
      confirmPassword: '',
      role: user?.role ?? 'USER',
    })
  }, [form, user])

  const onSubmit = async (data: ManagedUserFormValues) => {
    try {
      if (mode === 'create') {
        if (!data.password) {
          form.setError('password', { message: t('form.passwordRequired') })
          return
        }
        await createUser({
          firstName: data.firstName,
          lastName: data.lastName,
          email: data.email,
          phone: data.phone || null,
          password: data.password,
        })
      } else if (user) {
        await updateUser({
          userId: user.id,
          req: {
            firstName: data.firstName,
            lastName: data.lastName,
            email: data.email,
            phone: data.phone || null,
            password: data.password || undefined,
            role: data.role,
          },
        })
      }

      onSuccess()
    } catch {
      // The mutation already shows the error to the user.
    }
  }

  return (
    <Form {...form}>
      <form onSubmit={form.handleSubmit(onSubmit)} className="space-y-3">
        <FormField
          control={form.control}
          name="firstName"
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('form.firstName')}</FormLabel>
              <FormControl>
                <Input placeholder={t('form.firstName')} {...field} />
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
              <FormLabel>{t('form.lastName')}</FormLabel>
              <FormControl>
                <Input placeholder={t('form.lastName')} {...field} />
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
              <FormLabel>{t('form.email')}</FormLabel>
              <FormControl>
                <Input type="email" placeholder={t('form.email')} {...field} />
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
              <FormLabel>{t('form.phone')}</FormLabel>
              <FormControl>
                <PhoneInput
                  placeholder="00 00000-0000"
                  {...field}
                  onChange={(value) => field.onChange(value ?? '')}
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
        {mode === 'edit' && (
          <FormField
            control={form.control}
            name="role"
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('form.role')}</FormLabel>
                <Select onValueChange={field.onChange} value={field.value}>
                  <FormControl>
                    <SelectTrigger className="w-full">
                      <SelectValue placeholder={t('form.rolePlaceholder')} />
                    </SelectTrigger>
                  </FormControl>
                  <SelectContent>
                    <SelectItem value="USER">{t('role.user')}</SelectItem>
                    <SelectItem value="ADMIN">{t('role.admin')}</SelectItem>
                  </SelectContent>
                </Select>
                <FormMessage />
              </FormItem>
            )}
          />
        )}
        <FormField
          control={form.control}
          name="password"
          render={({ field }) => (
            <FormItem>
              <FormLabel>
                {mode === 'create' ? t('form.password') : t('form.newPassword')}
              </FormLabel>
              <FormControl>
                <PasswordInput placeholder={t('form.password')} {...field} />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
        <FormField
          control={form.control}
          name="confirmPassword"
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('form.confirmPassword')}</FormLabel>
              <FormControl>
                <PasswordInput placeholder={t('form.confirmPassword')} {...field} />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
        <Button
          type="submit"
          className="w-full"
          disabled={isPending || (mode === 'edit' && !form.formState.isDirty)}
        >
          {isPending ? (
            <>
              <span>{mode === 'create' ? t('create.busy') : t('edit.busy')}</span>
              <Loader2Icon className="ml-2 size-4 animate-spin" />
            </>
          ) : mode === 'create' ? (
            t('create.submit')
          ) : (
            t('edit.submit')
          )}
        </Button>
      </form>
    </Form>
  )
}
