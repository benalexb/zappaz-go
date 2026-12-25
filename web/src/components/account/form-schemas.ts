import { z } from 'zod'
import { t } from '@/i18n'

// The messages are functions, so Zod resolves them in the language active when it validates.

export const profileSchema = z.object({
  firstName: z
    .string()
    .trim()
    .min(1, { error: () => t('account:profile.firstNameRequired') })
    .max(100, { error: () => t('tooLong', { max: 100 }) }),
  lastName: z
    .string()
    .trim()
    .min(1, { error: () => t('account:profile.lastNameRequired') })
    .max(100, { error: () => t('tooLong', { max: 100 }) }),
  email: z
    .string()
    .trim()
    .pipe(z.email({ error: () => t('account:profile.emailInvalid') })),
  phone: z.string().regex(/^\+?\d{7,15}$/, { error: () => t('account:profile.phoneInvalid') }),
})

export const passwordSchema = z
  .object({
    currentPassword: z.string().min(1, { error: () => t('account:password.currentRequired') }),
    password: z
      .string()
      .min(8, { error: () => t('account:password.tooShort') })
      .max(128, { error: () => t('tooLong', { max: 128 }) }),
    confirmPassword: z.string().min(1, { error: () => t('account:password.confirmRequired') }),
  })
  .refine((data) => data.password === data.confirmPassword, {
    path: ['confirmPassword'],
    error: () => t('account:password.mismatch'),
  })
