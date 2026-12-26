import { z } from 'zod'
// Several chunks import this file, and one of them can run before main.tsx.
import '@/configure-zod'

const detailsSchema = z.object({
  code: z.string().optional(),
  message: z.string().optional(),
  issues: z.array(z.object({ path: z.string() })).default([]),
})
// The API wraps these fields in `error`. The answers of /api/auth itself have them at the top.
const bodySchema = z.union([
  z.object({ error: detailsSchema }).transform((body) => body.error),
  detailsSchema,
])

/**
 * A failed request. `message` is the server's English text, for logs and for developers.
 * To show the failure to a person, use `errorText` or `useErrorText`.
 */
export class ApiError extends Error {
  status: number
  /** Which failure it was, from `internal/apperr`. Missing when the answer did not come from the API. */
  code?: string
  /** The fields that the server rejected. */
  issues: { path: string }[]

  constructor(message: string, status: number, body?: unknown) {
    const details = bodySchema.safeParse(body).data
    super(details?.message ?? message)
    this.name = 'ApiError'
    this.status = status
    this.code = details?.code
    this.issues = details?.issues ?? []
  }
}

/**
 * The server refused the request, so it did nothing. Any other failure, such as a timeout or a 5xx,
 * can come after the work was done.
 */
export const isRefused = (error: unknown): error is ApiError =>
  error instanceof ApiError && error.status >= 400 && error.status < 500
