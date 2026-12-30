import { useAtomValue } from 'jotai'
import { chatOriginalsEffectAtom, chatTranscriptsEffectAtom } from '@/atoms/chat-stored'
import { chatTranslationEffectAtom } from '@/atoms/chat-translation'
import { lateOriginalsEffectAtom } from '@/atoms/chat-writing'

/** What loads and translates in the background while the chat page is open. */
export function useChatTranslationEffects() {
  useAtomValue(chatTranslationEffectAtom)
  useAtomValue(lateOriginalsEffectAtom)
  useAtomValue(chatOriginalsEffectAtom)
  useAtomValue(chatTranscriptsEffectAtom)
}
