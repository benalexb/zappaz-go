import { ChartNoAxesColumnIncreasing, Check } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { MessageDTO } from '@/lib/chat/schemas'
import MessageText from './message-text'

export default function MessagePoll({ poll }: { poll: MessageDTO['poll'] }) {
  const { t } = useTranslation('chat')
  if (!poll) return null
  const voters = poll.votes.filter((vote) => vote.selectedOptions.length > 0).length
  const selected = new Set(
    poll.votes.filter((vote) => vote.fromMe).flatMap((vote) => vote.selectedOptions),
  )
  return (
    <section
      data-slot="message-poll"
      aria-label={t('poll.title')}
      className="w-72 max-w-full space-y-3 text-sm"
    >
      <div className="flex items-center gap-2 text-xs font-medium text-muted-foreground">
        <ChartNoAxesColumnIncreasing className="size-4" aria-hidden="true" />
        {t('poll.title')}
      </div>
      <div className="font-semibold">
        <MessageText text={poll.name} />
      </div>
      <p className="text-xs text-muted-foreground">
        {poll.selectableOptionsCount === 1
          ? t('poll.single')
          : poll.selectableOptionsCount > 1
            ? t('poll.upTo', { max: poll.selectableOptionsCount })
            : t('poll.multiple')}
      </p>
      <ul className="space-y-3" aria-label={t('poll.results')}>
        {poll.options.map((option) => (
          <li key={option.hash} className="space-y-1.5">
            <div className="flex items-start gap-2">
              <span className="mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full border border-primary/50">
                {selected.has(option.hash) && (
                  <Check className="size-3 text-primary" aria-label={t('poll.yourChoice')} />
                )}
              </span>
              <span className="min-w-0 flex-1 break-words">{option.name}</span>
              <span className="text-xs tabular-nums text-muted-foreground">{option.votes}</span>
            </div>
            <meter
              aria-label={option.name}
              value={option.votes}
              min={0}
              max={Math.max(voters, option.votes, 1)}
              className="sr-only"
            />
            <div
              aria-hidden="true"
              className="ml-6 h-1.5 overflow-hidden rounded-full bg-foreground/10"
            >
              <div
                className="h-full rounded-full bg-primary"
                style={{ width: `${voters ? Math.min(100, (option.votes / voters) * 100) : 0}%` }}
              />
            </div>
          </li>
        ))}
      </ul>
      <p className="border-t border-foreground/10 pt-2 text-xs text-muted-foreground">
        {t('poll.voters', { count: voters })}
      </p>
    </section>
  )
}
