import { i18n, t } from '@/i18n'
import type en from '@/locales/en'
import { ApiError } from './api-error'

type Code = keyof (typeof en)['catalog']['errors']['codes']

const isTranslated = (code: string): code is Code => i18n.exists(`errors:codes.${code}`)

/**
 * What to tell a person about a failure: the text for its code or, when the code says nothing,
 * `fallback`, which names the action that failed. Never the message of the error, which is
 * technical and in English. In components use `useErrorText`, which follows a language change.
 */
export function errorText(
  error: unknown,
  fallback: string,
  translate: (key: `errors:codes.${Code}`) => string = t,
): string {
  const code = error instanceof ApiError ? error.code : undefined
  return code && isTranslated(code) ? translate(`errors:codes.${code}`) : fallback
}
