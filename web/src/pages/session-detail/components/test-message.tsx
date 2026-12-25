'use client'

import { useAtom } from 'jotai'
import { Loader2Icon } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { sendTestMessageAtom } from '@/atoms/message'
import { Button } from '@/components/ui/button'
import InputPhone from '@/components/ui/inputPhone'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import type { SessionSchema, TestMessageType } from '@/services/types'

export default function TestMessage({ session }: { session: SessionSchema }) {
  const { t } = useTranslation('sessions')
  const [phone, setPhone] = useState('')
  const [filter, setFilter] = useState<TestMessageType>('text')
  const [{ isPending, mutate: sendTestMessage }] = useAtom(sendTestMessageAtom)

  const handleSendTestMessage = async () => {
    if (!phone) return
    sendTestMessage({
      sessionId: session.id,
      req: {
        number: phone,
        type: filter,
      },
    })
  }

  return (
    <>
      <div className="mb-6">
        <h2 className="font-semibold text-lg">{t('testMessage.title')}</h2>
        <p className="text-xs text-muted-foreground">{t('testMessage.description')}</p>
      </div>
      <div className="w-full flex items-center gap-4 flex-wrap">
        <div>
          <InputPhone value={phone} setValue={setPhone} />
        </div>
        <div className="grid gap-3">
          <Label htmlFor="test-message-type">{t('testMessage.type')}</Label>
          <Select
            value={filter}
            onValueChange={(value: string) => setFilter(value as TestMessageType)}
          >
            <SelectTrigger id="test-message-type" className="w-45">
              <SelectValue placeholder={t('testMessage.types.text')} />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="text">{t('testMessage.types.text')}</SelectItem>
              <SelectItem value="audio">{t('testMessage.types.audio')}</SelectItem>
              <SelectItem value="image">{t('testMessage.types.image')}</SelectItem>
              <SelectItem value="video">{t('testMessage.types.video')}</SelectItem>
              <SelectItem value="document">{t('testMessage.types.document')}</SelectItem>
              <SelectItem value="contact">{t('testMessage.types.contact')}</SelectItem>
              <SelectItem value="location">{t('testMessage.types.location')}</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div className="grid self-end">
          <Button
            className="w-20!"
            onClick={handleSendTestMessage}
            disabled={isPending || !phone}
            aria-label={isPending ? t('testMessage.sending') : t('testMessage.sendLabel')}
          >
            {isPending ? <Loader2Icon className="animate-spin" size={16} /> : t('testMessage.send')}
          </Button>
        </div>
      </div>
    </>
  )
}
