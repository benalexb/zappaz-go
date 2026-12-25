import { request } from '@/lib/api-client'
import type {
  ConfigSessionSchema,
  ConnectSession,
  CreateSessionRequest,
  PaginatedResponse,
  SendMessageHistoryResponse,
  SessionSchema,
  UpdateSessionRequest,
} from './types'

export const DEFAULT_SESSION_CONFIG: Readonly<ConfigSessionSchema> = {
  signatureEnabled: false,
  signatureName: '',
  messageOnCall: '',
  rejectCalls: false,
  ignoreGroups: false,
  markOnlineOnConnect: false,
  syncFullHistory: false,
}

export function createSession(req: CreateSessionRequest) {
  return request<SessionSchema>('/api/v1/session', {
    method: 'POST',
    body: {
      displayName: req.displayName,
      config: { ...DEFAULT_SESSION_CONFIG, ...req.config },
    },
  })
}

/** Reads every page: a user can have more sessions than the 100 of the largest page. */
export async function getAllSessions(archived: boolean, signal?: AbortSignal) {
  const sessions: SessionSchema[] = []
  let page = 1
  let result: PaginatedResponse<SessionSchema>
  do {
    result = await request<PaginatedResponse<SessionSchema>>(
      `/api/v1/session?archived=${archived}&page=${page}&pageSize=100`,
      { signal },
    )
    sessions.push(...result.data)
    page++
  } while ((page - 1) * 100 < Number(result.total))
  return sessions
}

export async function getSessions(signal?: AbortSignal) {
  return { data: await getAllSessions(false, signal) }
}

export function getSessionById(sessionId: string) {
  return request<SessionSchema>(`/api/v1/session/${sessionId}`)
}

export function connectSession(sessionId: string) {
  return request<ConnectSession>(`/api/v1/session/${sessionId}/connect`, {
    method: 'POST',
    body: {},
  })
}

export function logoutSession(sessionId: string) {
  return request(`/api/v1/session/${sessionId}/logout`, { method: 'PUT', body: {} })
}

export function updateSession(sessionId: string, req: UpdateSessionRequest) {
  return request<SessionSchema>(`/api/v1/session/${sessionId}`, { method: 'PUT', body: req })
}

export function removeSession(sessionId: string) {
  return request(`/api/v1/session/${sessionId}/remove`, { method: 'DELETE' })
}

export function getSendMessageHistory(
  sessionId: string,
  granularity = 'day',
  startDate?: string,
  endDate?: string,
) {
  return request<SendMessageHistoryResponse>(`/api/v1/session/${sessionId}/send-message-history`, {
    params: { granularity, startDate, endDate },
  })
}
