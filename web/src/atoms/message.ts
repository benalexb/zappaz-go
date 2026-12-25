import { atomWithMutation, queryClientAtom } from 'jotai-tanstack-query'
import { toast } from 'sonner'
import { t } from '@/i18n'
import { errorText } from '@/lib/error-text'
import {
  sendAudio,
  sendContact,
  sendDocument,
  sendImage,
  sendLocation,
  sendTestMessage,
  sendText,
  sendVideo,
} from '@/services/message'
import type {
  SendAudioMessageRequest,
  SendContactMessageRequest,
  SendDocumentMessageRequest,
  SendImageMessageRequest,
  SendLocationMessageRequest,
  SendTestMessageRequest,
  SendTextMessageRequest,
  SendVideoMessageRequest,
} from '@/services/types'
import { sessionKeys } from './session'

// --- Mutations ---

export const sendTextAtom = atomWithMutation((get) => ({
  mutationKey: ['sendText'],
  mutationFn: async ({ sessionId, req }: { sessionId: string; req: SendTextMessageRequest }) => {
    return await sendText(sessionId, req)
  },
  onSuccess: (_data, variables) => {
    const queryClient = get(queryClientAtom)
    queryClient.invalidateQueries({
      queryKey: sessionKeys.history(variables.sessionId),
    })
    toast.success(t('sessions:sent.text'))
  },
  onError: (error: Error) => {
    toast.error(errorText(error, t('sessions:sendFailed.text')))
  },
}))

export const sendAudioAtom = atomWithMutation((get) => ({
  mutationKey: ['sendAudio'],
  mutationFn: async ({ sessionId, req }: { sessionId: string; req: SendAudioMessageRequest }) => {
    return await sendAudio(sessionId, req)
  },
  onSuccess: (_data, variables) => {
    const queryClient = get(queryClientAtom)
    queryClient.invalidateQueries({
      queryKey: sessionKeys.history(variables.sessionId),
    })
    toast.success(t('sessions:sent.audio'))
  },
  onError: (error: Error) => {
    toast.error(errorText(error, t('sessions:sendFailed.audio')))
  },
}))

export const sendImageAtom = atomWithMutation((get) => ({
  mutationKey: ['sendImage'],
  mutationFn: async ({ sessionId, req }: { sessionId: string; req: SendImageMessageRequest }) => {
    return await sendImage(sessionId, req)
  },
  onSuccess: (_data, variables) => {
    const queryClient = get(queryClientAtom)
    queryClient.invalidateQueries({
      queryKey: sessionKeys.history(variables.sessionId),
    })
    toast.success(t('sessions:sent.image'))
  },
  onError: (error: Error) => {
    toast.error(errorText(error, t('sessions:sendFailed.image')))
  },
}))

export const sendVideoAtom = atomWithMutation((get) => ({
  mutationKey: ['sendVideo'],
  mutationFn: async ({ sessionId, req }: { sessionId: string; req: SendVideoMessageRequest }) => {
    return await sendVideo(sessionId, req)
  },
  onSuccess: (_data, variables) => {
    const queryClient = get(queryClientAtom)
    queryClient.invalidateQueries({
      queryKey: sessionKeys.history(variables.sessionId),
    })
    toast.success(t('sessions:sent.video'))
  },
  onError: (error: Error) => {
    toast.error(errorText(error, t('sessions:sendFailed.video')))
  },
}))

export const sendDocumentAtom = atomWithMutation((get) => ({
  mutationKey: ['sendDocument'],
  mutationFn: async ({
    sessionId,
    req,
  }: {
    sessionId: string
    req: SendDocumentMessageRequest
  }) => {
    return await sendDocument(sessionId, req)
  },
  onSuccess: (_data, variables) => {
    const queryClient = get(queryClientAtom)
    queryClient.invalidateQueries({
      queryKey: sessionKeys.history(variables.sessionId),
    })
    toast.success(t('sessions:sent.document'))
  },
  onError: (error: Error) => {
    toast.error(errorText(error, t('sessions:sendFailed.document')))
  },
}))

export const sendContactAtom = atomWithMutation((get) => ({
  mutationKey: ['sendContact'],
  mutationFn: async ({ sessionId, req }: { sessionId: string; req: SendContactMessageRequest }) => {
    return await sendContact(sessionId, req)
  },
  onSuccess: (_data, variables) => {
    const queryClient = get(queryClientAtom)
    queryClient.invalidateQueries({
      queryKey: sessionKeys.history(variables.sessionId),
    })
    toast.success(t('sessions:sent.contact'))
  },
  onError: (error: Error) => {
    toast.error(errorText(error, t('sessions:sendFailed.contact')))
  },
}))

export const sendLocationAtom = atomWithMutation((get) => ({
  mutationKey: ['sendLocation'],
  mutationFn: async ({
    sessionId,
    req,
  }: {
    sessionId: string
    req: SendLocationMessageRequest
  }) => {
    return await sendLocation(sessionId, req)
  },
  onSuccess: (_data, variables) => {
    const queryClient = get(queryClientAtom)
    queryClient.invalidateQueries({
      queryKey: sessionKeys.history(variables.sessionId),
    })
    toast.success(t('sessions:sent.location'))
  },
  onError: (error: Error) => {
    toast.error(errorText(error, t('sessions:sendFailed.location')))
  },
}))

export const sendTestMessageAtom = atomWithMutation((get) => ({
  mutationKey: ['sendTestMessage'],
  mutationFn: ({ sessionId, req }: { sessionId: string; req: SendTestMessageRequest }) =>
    sendTestMessage(sessionId, req),
  onSuccess: (_data, variables) => {
    const queryClient = get(queryClientAtom)
    queryClient.invalidateQueries({
      queryKey: sessionKeys.history(variables.sessionId),
    })
    toast.success(t('sessions:sent.test'))
  },
  onError: (error: Error) => {
    toast.error(errorText(error, t('sessions:sendFailed.test')))
  },
}))
