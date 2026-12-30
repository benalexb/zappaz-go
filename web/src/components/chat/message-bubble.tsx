import { useAtomValue } from 'jotai'
import { type ComponentProps, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { spokenMessageAtom } from '@/atoms/chat-transcripts'
import { messageTranslationAtom } from '@/atoms/chat-translation'
import { messageOriginalAtom } from '@/atoms/chat-writing'
import type { OpenChatMedia } from '@/lib/chat/media-library'
import type { ReplyDTO } from '@/lib/chat/schemas'
import type { ChatMessage } from '@/lib/chat/types'
import { youtubeVideosInText } from '@/lib/chat/youtube'
import MessageActions from './messages/message-actions'
import type { AudioSender } from './messages/message-audio'
import MessageContent from './messages/message-content'
import MessageFrame from './messages/message-frame'
import MessageMetadata from './messages/message-metadata'
import MessageReactions from './messages/message-reactions'
import MessageReply from './messages/message-reply'
import MessageTranscript from './messages/message-transcript'
import MessageTranslation, { MessageOriginal } from './messages/message-translation'

export default function MessageBubble({
  message,
  quotedMessage,
  contactName,
  sender,
  audioSender,
  grouped = false,
  highlighted = false,
  onNavigateReply,
  onOpenMedia,
}: {
  message: ChatMessage
  quotedMessage?: ChatMessage
  contactName?: string
  sender?: ComponentProps<typeof MessageFrame>['sender']
  audioSender?: AudioSender
  grouped?: boolean
  highlighted?: boolean
  onNavigateReply?: (reply: ReplyDTO) => void
  onOpenMedia?: OpenChatMedia
}) {
  const { t } = useTranslation('chat')
  const { t: tMessage } = useTranslation('message')
  const spoken = useAtomValue(useMemo(() => spokenMessageAtom(message), [message]))
  const translation = useAtomValue(useMemo(() => messageTranslationAtom(spoken), [spoken]))
  const typed = useAtomValue(useMemo(() => messageOriginalAtom(message), [message]))
  // For a received message what the person wrote, and for a sent one what this person typed.
  const [original, setOriginal] = useState(false)
  if (message.type === 'album') return null

  const sticker = message.type === 'sticker' && !message.deletedAt
  const youtube =
    message.type === 'text' &&
    !message.deletedAt &&
    youtubeVideosInText(message.text ?? '').length > 0
  const linkPreview = message.type === 'text' && !message.deletedAt && !!message.linkPreview
  const location = message.type === 'location' && !message.deletedAt
  const visualMedia =
    (message.type === 'image' || message.type === 'video') &&
    message.media?.kind === message.type &&
    !message.deletedAt
  const documentMedia =
    message.type === 'document' && message.media?.kind === 'document' && !message.deletedAt
  const contactCard =
    message.type === 'contact' && message.contacts.length > 0 && !message.deletedAt
  const interactiveCard = !!message.interactive && !message.deletedAt
  const voice = message.type === 'audio' && !!message.media && !message.localStatus
  const other =
    translation?.state === 'done' && !original ? translation.text : original ? typed : null
  const shown = other === null ? message : { ...message, text: other }
  return (
    <MessageFrame
      id={message.id}
      fromMe={message.fromMe}
      sender={sender}
      sticker={sticker}
      compactMedia={
        visualMedia ||
        documentMedia ||
        contactCard ||
        interactiveCard ||
        youtube ||
        linkPreview ||
        location
      }
      grouped={grouped}
      highlighted={highlighted}
    >
      {message.deletedAt ? (
        <p className="text-sm italic text-muted-foreground">{tMessage('deleted')}</p>
      ) : (
        <>
          <MessageReply
            reply={message.replyTo}
            quotedMessage={quotedMessage}
            contactName={contactName}
            onNavigate={onNavigateReply}
          />
          <MessageContent
            message={voice ? message : shown}
            onOpenMedia={onOpenMedia}
            tile={grouped}
            mediaOverlay={
              visualMedia || documentMedia || contactCard || interactiveCard ? (
                <MessageMetadata message={message} overlay={visualMedia} />
              ) : undefined
            }
            audioSender={
              audioSender ?? {
                name: message.fromMe ? t('you') : (message.sender.name ?? t('contactFallback')),
                avatarUrl: null,
              }
            }
          />
          {voice && message.messageId && (
            <MessageTranscript message={message} text={other ?? spoken.text} />
          )}
          {translation && (
            <MessageTranslation
              message={spoken}
              translation={translation}
              original={original}
              onOriginalChange={setOriginal}
              className={youtube || linkPreview ? 'px-2' : undefined}
            />
          )}
          {typed !== null && (
            <MessageOriginal
              original={original}
              onOriginalChange={setOriginal}
              className={youtube || linkPreview ? 'px-2' : undefined}
            />
          )}
          <MessageReactions reactions={message.reactions} />
          {!message.localStatus && message.messageId && (
            <MessageActions message={message} copyText={other ?? (voice ? spoken.text : null)} />
          )}
        </>
      )}
      {!visualMedia &&
        !documentMedia &&
        !contactCard &&
        !interactiveCard &&
        (youtube || linkPreview || location ? (
          <div className="px-2 pb-1">
            <MessageMetadata message={message} />
          </div>
        ) : (
          <MessageMetadata message={message} standalone={sticker} />
        ))}
    </MessageFrame>
  )
}
