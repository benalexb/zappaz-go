import { Component, type ReactNode, Suspense } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'

interface LazyContentProps {
  children: ReactNode
  /** Shown while the content loads. */
  fallback: ReactNode
  /** A change of this value after a failure shows the children again, for example on another page. */
  resetKey?: string
  /** Adds a way out of the error, for content that hides the controls around it. */
  onBack?: () => void
  /** What the person can still do after a failure. */
  hint?: string
}

/** Content from `lazy()`. When its file does not load, only this part shows an error and the rest of the app goes on. */
export class LazyContent extends Component<LazyContentProps, { failed: boolean }> {
  state = { failed: false }

  static getDerivedStateFromError() {
    return { failed: true }
  }

  componentDidUpdate(previous: LazyContentProps) {
    if (this.state.failed && previous.resetKey !== this.props.resetKey)
      this.setState({ failed: false })
  }

  render() {
    if (this.state.failed) return <LoadError onBack={this.props.onBack} hint={this.props.hint} />
    return <Suspense fallback={this.props.fallback}>{this.props.children}</Suspense>
  }
}

// It does not reload by itself: that could lose files or a recording that a person is about to send, or repeat without end.
function LoadError({ onBack, hint }: Pick<LazyContentProps, 'onBack' | 'hint'>) {
  const { t } = useTranslation(['layout', 'common'])
  return (
    <div
      role="alert"
      className="flex min-h-40 w-full flex-1 flex-col items-center justify-center gap-4 p-6 text-center text-sm text-muted-foreground"
    >
      <p>{t('error.content')}</p>
      {hint && <p className="text-xs">{hint}</p>}
      <div className="flex gap-2">
        {onBack && (
          <Button type="button" variant="outline" onClick={onBack}>
            {t('common:back')}
          </Button>
        )}
        <Button type="button" variant="outline" onClick={() => window.location.reload()}>
          {t('error.reload')}
        </Button>
      </div>
    </div>
  )
}
