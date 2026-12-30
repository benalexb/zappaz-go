import { z } from 'zod'
import { t } from '@/i18n'
import { aiProviders } from '@/lib/ai-connections'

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

// The server accepts only these characters.
const visibleAscii = /^[!-~]*$/

const isAiAddress = (value: string) => {
  // `URL` repairs what the server refuses, such as a missing slash or an accent in the host.
  if (!/^https:\/\/[^/]/i.test(value) || !visibleAscii.test(value)) return false
  try {
    const { username, password } = new URL(value)
    return !username && !password && !/[?#]/.test(value)
  } catch {
    return false
  }
}

/** The form that adds or edits a connection. An existing connection keeps its key when the field is empty. */
export const aiConnectionFormSchema = (keyRequired: boolean) =>
  z
    .object({
      provider: z.enum(aiProviders),
      baseUrl: z
        .string()
        .trim()
        .max(500, { error: () => t('tooLong', { max: 500 }) }),
      apiKey: z
        .string()
        .trim()
        .min(keyRequired ? 1 : 0, { error: () => t('account:ai.keyRequired') })
        .max(512, { error: () => t('tooLong', { max: 512 }) })
        .regex(visibleAscii, { error: () => t('account:ai.keyInvalid') }),
      model: z
        .string()
        .trim()
        .min(1, { error: () => t('account:ai.modelRequired') })
        .max(200, { error: () => t('tooLong', { max: 200 }) })
        .regex(visibleAscii, { error: () => t('account:ai.modelInvalid') }),
      transcriptionModel: z
        .string()
        .trim()
        .max(200, { error: () => t('tooLong', { max: 200 }) })
        .regex(visibleAscii, { error: () => t('account:ai.modelInvalid') }),
    })
    .refine(({ provider, baseUrl }) => provider !== 'compatible' || isAiAddress(baseUrl), {
      path: ['baseUrl'],
      error: () => t('account:ai.addressInvalid'),
      // Also when another field is wrong, so that the person sees every problem at once.
      when: () => true,
    })
