import { useSetAtom } from 'jotai'
import { useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate, useSearchParams } from 'react-router'
import { toast } from 'sonner'
import { finishOpenRouterAtom } from '@/atoms/ai-connections'
import { Spinner } from '@/components/ui/spinner'
import { defaultAiModels, defaultTranscriptionModels } from '@/lib/ai-connections'

/** Where OpenRouter sends the browser. The account page shows the rest. */
export default function OpenRouterReturnPage() {
  const { t } = useTranslation('account')
  const finish = useSetAtom(finishOpenRouterAtom)
  const [query] = useSearchParams()
  const navigate = useNavigate()
  const done = useRef(false)
  useEffect(() => {
    if (done.current) return
    done.current = true
    const code = query.get('code')
    const state = query.get('state')
    // OpenRouter sends no code when the person cancels.
    if (code && state)
      void finish({
        code,
        state,
        model: defaultAiModels.openrouter,
        transcriptionModel: defaultTranscriptionModels.openrouter,
      })
    else toast.info(t('ai.openRouterCancelled'))
    // The code works once, so it must not stay in the address or in the history.
    void navigate('/account', { replace: true, state: { section: 'ai' } })
  }, [finish, navigate, query, t])
  return (
    <div className="flex min-h-40 w-full items-center justify-center">
      <Spinner className="size-6 text-primary" aria-label={t('ai.openRouterConnecting')} />
    </div>
  )
}
