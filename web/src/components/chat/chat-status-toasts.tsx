import { useAtomValue, useSetAtom } from 'jotai'
import { useEffect, useEffectEvent, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router'
import { toast } from 'sonner'
import {
  chatConnectionStatusAtom,
  chatConversationPagesAtom,
  chatMessagePagesAtom,
  chatReconnectAttemptAtom,
  chatSessionStateAtom,
  chatSubscribedSessionIdAtom,
} from '@/atoms/chat-cache'
import { acknowledgeChatSyncErrorAtom } from '@/atoms/realtime-chat'
import { chatSessionIdAtom } from '@/atoms/ui'
import { useErrorText } from '@/hooks/use-error-text'

function SessionStatusToasts({ sessionId }: { sessionId: string }) {
  const errorText = useErrorText()
  const { t } = useTranslation(['chat', 'errors'])
  const status = useAtomValue(chatConnectionStatusAtom)
  const state = useAtomValue(chatSessionStateAtom)
  const subscribedSessionId = useAtomValue(chatSubscribedSessionIdAtom)
  const session = subscribedSessionId === sessionId ? state : null
  const conversations = useAtomValue(chatConversationPagesAtom)
  const messages = useAtomValue(chatMessagePagesAtom)
  const messagesEnabled = messages.isEnabled
  const reconnect = useSetAtom(chatReconnectAttemptAtom)
  const navigate = useNavigate()
  const acknowledgeSyncError = useSetAtom(acknowledgeChatSyncErrorAtom)
  const wasSyncing = useRef(false)
  const previousConnection = useRef(status)
  const previousWhatsApp = useRef<boolean | null>(null)
  const connectionId = `chat:${sessionId}:connection`
  const whatsappId = `chat:${sessionId}:whatsapp`
  const syncId = `chat:${sessionId}:sync`
  const historyId = `chat:${sessionId}:history`
  const reloadHistory = useEffectEvent(() => {
    void conversations.refetch()
    if (messagesEnabled) void messages.refetch()
  })

  useEffect(
    () => () => {
      for (const id of [connectionId, whatsappId, syncId, historyId]) toast.dismiss(id)
    },
    [connectionId, whatsappId, syncId, historyId],
  )

  useEffect(() => {
    const previous = previousConnection.current
    previousConnection.current = status
    const options = {
      id: connectionId,
      duration: Infinity,
      action: undefined,
      description: undefined,
    }
    switch (status) {
      case 'connecting':
        toast.loading(t('status.connecting'), options)
        break
      case 'open':
        if (previous !== 'open') toast.success(t('status.open'), { ...options, duration: 4000 })
        break
      case 'closed':
      case 'error':
        toast.error(t('status.closed'), {
          ...options,
          description: t('status.closedDescription'),
          action: {
            label: t('status.reconnect'),
            onClick: () => reconnect((attempt) => attempt + 1),
          },
        })
        break
      case 'unauthorized':
        toast.error(t('status.unauthorized'), {
          ...options,
          action: { label: t('status.signIn'), onClick: () => navigate('/sign-in') },
        })
        break
      case 'forbidden':
        toast.error(t('status.forbidden'), options)
        break
      default:
        toast.dismiss(connectionId)
    }
  }, [status, connectionId, reconnect, navigate, t])

  const connected = session ? session.connected && session.enabled : null
  useEffect(() => {
    const previous = previousWhatsApp.current
    previousWhatsApp.current = connected
    if (connected === null) {
      toast.dismiss(whatsappId)
    } else if (!connected) {
      toast.warning(t('status.whatsappDisconnected'), {
        id: whatsappId,
        duration: Infinity,
        action: {
          label: t('status.openSession'),
          onClick: () => navigate(`/sessions/${sessionId}`),
        },
      })
    } else if (previous === false) {
      toast.success(t('status.whatsappConnected'), {
        id: whatsappId,
        duration: 4000,
        action: undefined,
      })
    }
  }, [connected, whatsappId, navigate, sessionId, t])

  const syncStatus = session?.syncStatus
  const phase = session?.syncProgress?.phase
  const count = session?.syncProgress?.messages
  const errorId = session?.syncProgress?.errorId
  useEffect(() => {
    const options = {
      id: syncId,
      duration: Infinity,
      action: undefined,
      description: undefined,
      closeButton: false,
    }
    if (phase === 'saving') {
      wasSyncing.current = true
      const failing = syncStatus === 'error'
      toast.loading(t('sync.running'), {
        ...options,
        description:
          count === undefined
            ? failing
              ? t('sync.failing')
              : undefined
            : t(failing ? 'sync.progressFailing' : 'sync.progress', { count }),
      })
    } else if (syncStatus === 'error' || phase === 'error') {
      wasSyncing.current = false
      const acknowledge = () => {
        if (errorId) void acknowledgeSyncError({ sessionId, errorId })
      }
      toast.warning(t('sync.partial'), {
        ...options,
        closeButton: true,
        description: t('sync.partialDescription'),
        onDismiss: acknowledge,
        action: {
          label: t('sync.reload'),
          onClick: () => {
            acknowledge()
            reloadHistory()
          },
        },
      })
    } else if (phase === 'complete') {
      toast.dismiss(syncId)
      if (wasSyncing.current)
        toast.success(t('sync.done'), {
          ...options,
          duration: 5000,
        })
      wasSyncing.current = false
    } else if (syncStatus === 'syncing' || phase === 'waiting') {
      wasSyncing.current = true
      toast.loading(phase === 'waiting' ? t('sync.waiting') : t('sync.running'), {
        ...options,
        description: count === undefined ? undefined : t('sync.progress', { count }),
      })
    } else {
      wasSyncing.current = false
      toast.dismiss(syncId)
    }
  }, [syncStatus, phase, count, syncId, errorId, sessionId, acknowledgeSyncError, t])

  const error = conversations.error ?? messages.error
  useEffect(() => {
    if (!error || status !== 'open') {
      toast.dismiss(historyId)
      return
    }
    toast.error(t('sync.loadFailed'), {
      id: historyId,
      duration: Infinity,
      description: errorText(error, t('errors:loadFailed')),
      action: { label: t('sync.reload'), onClick: () => reloadHistory() },
    })
  }, [error, status, historyId, errorText, t])

  return null
}

export default function ChatStatusToasts() {
  const sessionId = useAtomValue(chatSessionIdAtom)
  return sessionId ? <SessionStatusToasts key={sessionId} sessionId={sessionId} /> : null
}
