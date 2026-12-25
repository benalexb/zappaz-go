'use client'

import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Combobox,
  ComboboxChip,
  ComboboxChips,
  ComboboxChipsInput,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxItem,
  ComboboxList,
  ComboboxValue,
  useComboboxAnchor,
} from '@/components/ui/combobox'

type Option = { value: string; label: string }

/** `chats.phoneNumberShare` as "Chats Phone Number Share". Event names are not translated. */
const eventLabel = (event: string) =>
  event
    .replace(/([a-z])([A-Z])/g, '$1 $2')
    .split(/[.\- ]/)
    .map((word) => word.charAt(0).toUpperCase() + word.slice(1))
    .join(' ')

export const webhookEvents: Option[] = [
  'blocklist.set',
  'blocklist.update',
  'call',
  'chats.delete',
  'chats.phoneNumberShare',
  'chats.update',
  'chats.upsert',
  'connection.update',
  'contacts.update',
  'contacts.upsert',
  'group-participants.update',
  'group.join-request',
  'groups.update',
  'groups.upsert',
  'inbound-message.upsert',
  'labels.association',
  'labels.edit',
  'message-receipt.update',
  'messages.delete',
  'messages.media-update',
  'messages.reaction',
  'messages.send',
  'messages.update',
  'messaging-history.set',
  'outbound-message.upsert',
  'presence.update',
].map((value) => ({ value, label: eventLabel(value) }))

interface MultiSelectWebhookProps {
  selectedEvents: Option[]
  setSelectedEvents: (events: Option[]) => void
}

export default function MultiSelectWebhook({
  selectedEvents,
  setSelectedEvents,
}: MultiSelectWebhookProps) {
  const { t } = useTranslation('webhooks')
  const anchor = useComboboxAnchor()
  const [portalContainer, setPortalContainer] = useState<HTMLElement | null>(null)
  useEffect(() => {
    setPortalContainer(anchor.current?.closest<HTMLElement>('[role="dialog"]') ?? null)
  }, [anchor])
  return (
    <Combobox
      multiple
      autoHighlight
      items={webhookEvents.map((event) => event.value)}
      value={selectedEvents.map((event) => event.value)}
      onValueChange={(values) =>
        setSelectedEvents(
          values.map(
            (value) =>
              webhookEvents.find((event) => event.value === value) ?? { value, label: value },
          ),
        )
      }
      itemToStringLabel={(value) =>
        webhookEvents.find((event) => event.value === value)?.label ?? value
      }
    >
      <ComboboxChips ref={anchor} className="w-full">
        <ComboboxValue>
          {(values: string[]) => (
            <>
              {values.map((value) => (
                <ComboboxChip key={value}>
                  {webhookEvents.find((event) => event.value === value)?.label ?? value}
                </ComboboxChip>
              ))}
              <ComboboxChipsInput
                aria-label={t('form.eventsPlaceholder')}
                placeholder={values.length ? '' : t('form.eventsPlaceholder')}
              />
            </>
          )}
        </ComboboxValue>
      </ComboboxChips>
      <ComboboxContent anchor={anchor} portalContainer={portalContainer}>
        <ComboboxEmpty>{t('form.eventsEmpty')}</ComboboxEmpty>
        <ComboboxList>
          {(item: string) => (
            <ComboboxItem key={item} value={item}>
              {webhookEvents.find((event) => event.value === item)?.label ?? item}
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  )
}
