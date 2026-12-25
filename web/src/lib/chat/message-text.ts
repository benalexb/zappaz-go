import type { TFunction } from 'i18next'
import type { MessageDTO } from './schemas'

type Translate = TFunction<'message'>
// A quote has only the type and the text.
type MessageBody = Pick<MessageDTO, 'type' | 'text'> &
  Partial<Pick<MessageDTO, 'system' | 'unavailable' | 'location'>>

function systemText(system: MessageDTO['system'] | undefined, t: Translate): string {
  if (system?.kind === 'disappearing_mode')
    return t(system.duration === 0 ? 'system.disappearingOff' : 'system.disappearingChanged')
  if (system?.kind === 'block_contact') {
    if (system.blocked === null) return t('system.blockChanged')
    return t(system.blocked ? 'system.blocked' : 'system.unblocked')
  }
  return t('type.system')
}

/**
 * What the message says. For albums, notices and unavailable messages the server fills `text` with
 * a placeholder in one language, for API clients, so the text comes from the other fields instead.
 */
export function messageText(message: MessageBody, t: Translate): string | null {
  switch (message.type) {
    case 'album':
      return t('type.album')
    case 'system':
      return systemText(message.system, t)
    case 'unavailable':
      return message.unavailable
        ? t(`unavailable.${message.unavailable.reason}`)
        : t('type.unavailable')
    case 'location':
      return message.location?.ended ? t('liveLocationEnded') : message.text
    default:
      return message.text
  }
}

/** One line for the conversation list and quotes. It names the type when there is no text. */
export function messagePreview(
  message: (MessageBody & Pick<MessageDTO, 'deletedAt'>) | null,
  t: Translate,
): string {
  if (!message) return t('none')
  if (message.deletedAt) return t('deleted')
  return messageText(message, t) || t(`type.${message.type}`)
}
