import { useAtomValue } from 'jotai'
import { useEffect, useRef, useState } from 'react'
import { mediaMaxFileSizeBytesAtom } from '@/atoms/media'
import { isRefused } from '@/lib/api-error'
import { encodeMentions, type Mention } from '@/lib/chat/mentions'

export interface PendingAttachment {
  id: string
  original: File
  file: File
  caption: string
  mentions: Mention[]
  uncertain: boolean
}

/** The workspace translates it, so that the text follows a language change. */
export type AttachmentQueueError =
  | { key: 'limitUnavailable' | 'files' | 'unconfirmed' }
  | { key: 'unconfirmedReason' | 'refused'; cause: unknown }

/** WhatsApp gets the numbers of the mentioned members, which can be longer than the names. */
export const captionTooLong = ({ caption, mentions }: PendingAttachment) =>
  encodeMentions(caption, mentions).text.length > 4096

export function useAttachmentQueue(
  onSend: (
    text: string,
    file?: File,
    voice?: boolean,
    mentions?: string[],
  ) => boolean | Promise<boolean>,
  disabled?: boolean,
) {
  const maxFileSizeBytes = useAtomValue(mediaMaxFileSizeBytesAtom)
  const maxFileSizeMb = maxFileSizeBytes === null ? null : maxFileSizeBytes / 1024 / 1024
  const [items, setItems] = useState<PendingAttachment[]>([])
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<AttachmentQueueError | null>(null)
  const busy = useRef(false)
  const active = useRef(true)
  const unavailable = useRef(disabled)
  useEffect(() => {
    unavailable.current = disabled
  }, [disabled])
  useEffect(() => {
    active.current = true
    return () => {
      active.current = false
    }
  }, [])
  const selected = items.find((item) => item.id === selectedId) ?? items[0]
  function add(files: File[], caption = '', mentions: Mention[] = []) {
    if (busy.current) return
    if (maxFileSizeBytes === null) {
      setError({ key: 'limitUnavailable' })
      return false
    }
    const valid = files.filter((file) => file.size > 0 && file.size <= maxFileSizeBytes)
    setError(valid.length !== files.length ? { key: 'files' } : null)
    const added = valid.map((file, index) => ({
      id: crypto.randomUUID(),
      original: file,
      file,
      caption: index === 0 ? caption : '',
      mentions: index === 0 ? mentions : [],
      uncertain: false,
    }))
    setItems((previous) => [...previous, ...added])
    if (added[0]) setSelectedId(added[0].id)
    return added.length > 0
  }
  function update(
    id: string,
    changes: Partial<Pick<PendingAttachment, 'file' | 'caption' | 'mentions'>>,
  ) {
    if (busy.current) return
    setItems((previous) =>
      previous.map((item) => (item.id === id && !item.uncertain ? { ...item, ...changes } : item)),
    )
  }
  function remove(id: string) {
    if (!busy.current) setItems((previous) => previous.filter((item) => item.id !== id))
  }
  function clear() {
    if (busy.current) return
    setItems([])
    setSelectedId(null)
    setError(null)
  }
  async function send() {
    if (
      busy.current ||
      disabled ||
      maxFileSizeBytes === null ||
      !items.length ||
      items.some(
        (item) => item.uncertain || captionTooLong(item) || item.file.size > maxFileSizeBytes,
      )
    )
      return
    busy.current = true
    setSending(true)
    setError(null)
    try {
      for (const item of items) {
        if (!active.current || unavailable.current) break
        let confirmed = false
        let failure: AttachmentQueueError = { key: 'unconfirmed' }
        try {
          const caption = encodeMentions(item.caption, item.mentions)
          confirmed = await onSend(caption.text, item.file, undefined, caption.mentions)
        } catch (cause) {
          failure = { key: isRefused(cause) ? 'refused' : 'unconfirmedReason', cause }
        }
        if (!active.current) break
        if (!confirmed) {
          setItems((previous) =>
            previous.map((current) =>
              current.id === item.id
                ? { ...current, uncertain: failure.key !== 'refused' }
                : current,
            ),
          )
          setError(failure)
          setSelectedId(item.id)
          break
        }
        setItems((previous) => previous.filter((current) => current.id !== item.id))
      }
    } finally {
      busy.current = false
      if (active.current) setSending(false)
    }
  }
  return {
    maxFileSizeBytes,
    maxFileSizeMb,
    items,
    selected,
    setSelectedId,
    sending,
    error,
    setError,
    add,
    update,
    remove,
    clear,
    send,
  }
}
