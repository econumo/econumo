import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { FileUp, Loader2 } from 'lucide-react'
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

// A failed finalisation and its retry, or a hint while one is under way. Read from the shared
// store, so the steps and the page show the same state.
export function ImportSetupStatus({ beside = false }: { beside?: boolean }) {
  const { t } = useTranslation()
  const online = useOnline()
  const finalizer = useImportFinalize()
  const [retrying, setRetrying] = useState(false)
  const retry = () => {
    setRetrying(true)
    void finalizer
      .retry()
      .catch(() => undefined)
      .finally(() => setRetrying(false))
  }
  if (finalizer.status === 'pending') {
    return (
      <p role="status" className="flex items-center gap-1.5 text-sm text-muted-foreground">
        <Loader2 aria-hidden className="size-4 animate-spin" />
        {t('onboarding.import_link.setting_up')}
      </p>
    )
  }
  if (finalizer.status !== 'failed') return null
  return (
    <div className={cn('flex flex-wrap items-center gap-2', beside && 'justify-end')}>
      <p role="alert" className="text-sm text-destructive">
        {t(finalizer.rowsLanded ? 'onboarding.import_link.setup_failed' : 'onboarding.import_link.setup_failed_no_rows')}
      </p>
      <Button type="button" variant="outline" size="sm" disabled={!online || retrying} onClick={retry}>
        {t('onboarding.import_link.retry_setup')}
      </Button>
    </div>
  )
}

// The wizard finalises what it imported itself; the link only opens it. The step places it
// beside the heading on desktop and under the intro on phones, by the same check as here.
export function ImportFileLink({ step, onImportResult }: ImportFileLinkProps) {
  const { t } = useTranslation()
  const online = useOnline()
  const beside = !useIsCompact()
  const finalizer = useImportFinalize()
  const [open, setOpen] = useState(false)
  // an unsettled upload's rows or accounts are in: a new upload now could bring them in twice
  const blocked = finalizer.status !== null

  const openWizard = () => {
    trackEvent(METRICS.ONBOARDING_IMPORT_OPEN, { step })
    setOpen(true)
  }

  return (
    <div className={cn('flex flex-col gap-1', beside ? 'max-w-xs shrink-0 items-end text-right' : 'items-start')}>
      <Button type="button" variant="link" className="h-11 gap-1.5 px-0" disabled={!online || blocked} onClick={openWizard}>
        <FileUp className="size-4" />
        {t('onboarding.import_link.open')}
      </Button>
      <ImportSetupStatus beside={beside} />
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
