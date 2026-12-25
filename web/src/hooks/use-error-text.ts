import { useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import { errorText } from '@/lib/error-text'

/** `errorText` for components. The function changes with the language, so the text does too. */
export function useErrorText() {
  const { t } = useTranslation(['common', 'errors'])
  return useCallback((error: unknown, fallback: string) => errorText(error, fallback, t), [t])
}
