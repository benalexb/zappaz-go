import { useEffect, useRef } from 'react'
import type { FieldPath, FieldValues, UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { ApiError } from '@/lib/api-error'

/**
 * Marks the fields that the server rejected. `error` is the current error of the mutation that
 * the form submits. Forms validate before they submit, so this only shows when the two rules differ.
 */
export function useServerIssues<T extends FieldValues>(
  { getFieldState, getValues, setError }: UseFormReturn<T>,
  error: unknown,
) {
  const { t } = useTranslation('errors')
  const message = t('invalidField')
  // A mutation keeps its last error, which may come from before this form was opened.
  const handled = useRef(error)
  const shown = useRef(message)

  useEffect(() => {
    const names = Object.keys(getValues()) as FieldPath<T>[]
    const isField = (part: string): part is FieldPath<T> => names.some((name) => name === part)
    const marked = new Set<FieldPath<T>>()
    // A language change: the errors set below have no type, so `Form` leaves them alone.
    if (shown.current !== message)
      for (const name of names)
        if (getFieldState(name).error?.message === shown.current) marked.add(name)
    if (handled.current !== error && error instanceof ApiError)
      for (const { path } of error.issues) {
        // `config.signatureName` and `headers.X-Token` belong to signatureName and headers.
        const name = path.split('.').find(isField)
        if (name) marked.add(name)
      }
    handled.current = error
    shown.current = message
    for (const name of marked) setError(name, { message })
  }, [error, message, getFieldState, getValues, setError])
}
