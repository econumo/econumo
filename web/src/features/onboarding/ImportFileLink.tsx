import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { FileUp } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { ImportWizard } from '@/features/csvImport/ImportWizard'
import { useIsCompact } from '@/hooks/useIsCompact'
import { useOnline } from '@/hooks/useOnline'
import { METRICS, trackEvent } from '@/lib/metrics'
import { cn } from '@/lib/utils'
import type { StepBodyProps } from './OnboardingPage'
import { useImportFinalize } from './importFinalize'

interface ImportFileLinkProps {
  step: 'categories' | 'accounts'
  onImportResult?: StepBodyProps['onImportResult']
}

// The wizard finalises what it imported itself; the link only opens it and offers the retry of a
// failed finalisation, read from the shared store so it shows on either step. The step places it
// beside the heading on desktop and under the intro on phones, by the same check as here.
export function ImportFileLink({ step, onImportResult }: ImportFileLinkProps) {
  const { t } = useTranslation()
  const online = useOnline()
  const beside = !useIsCompact()
  const finalizer = useImportFinalize()
  const [open, setOpen] = useState(false)
  const [retrying, setRetrying] = useState(false)
  // the rows of an unsettled upload are in: a new upload now could import them twice
  const blocked = finalizer.status !== null

  const openWizard = () => {
    trackEvent(METRICS.ONBOARDING_IMPORT_OPEN, { step })
    setOpen(true)
  }
  const retry = () => {
    setRetrying(true)
    void finalizer
      .retry()
      .catch(() => undefined)
      .finally(() => setRetrying(false))
  }

  return (
    <div className={cn('flex flex-col gap-1', beside ? 'max-w-xs shrink-0 items-end text-right' : 'items-start')}>
      <Button type="button" variant="link" className="h-11 gap-1.5 px-0" disabled={!online || blocked} onClick={openWizard}>
        <FileUp className="size-4" />
        {t('onboarding.import_link.open')}
      </Button>
      {finalizer.status === 'failed' ? (
        <div className={cn('flex flex-wrap items-center gap-2', beside && 'justify-end')}>
          <p role="alert" className="text-sm text-destructive">
            {t('onboarding.import_link.setup_failed')}
          </p>
          <Button type="button" variant="outline" size="sm" disabled={!online || retrying} onClick={retry}>
            {t('onboarding.import_link.retry_setup')}
          </Button>
        </div>
      ) : null}
      <ImportWizard
        open={open}
        onClose={() => setOpen(false)}
        onComplete={(result, retryChunks) => {
          if (result.failed > 0 || (result.unconfirmed ?? 0) > 0) onImportResult?.(result, retryChunks)
        }}
      />
    </div>
  )
}
