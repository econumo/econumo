import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { FileUp, Loader2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { ImportWizard } from '@/features/csvImport/ImportWizard'
import { useIsCompact } from '@/hooks/useIsCompact'
import { useOnline } from '@/hooks/useOnline'
import { METRICS, trackEvent } from '@/lib/metrics'
import { isPhone } from '@/lib/platform'
import { cn } from '@/lib/utils'
import type { StepBodyProps } from './OnboardingPage'
import { useImportFinalize } from './importFinalize'

interface ImportFileLinkProps {
  step: 'categories' | 'accounts'
  onImportResult?: StepBodyProps['onImportResult']
}

// A failed finalisation and its retry, or a hint while one is under way. Read from the shared
// store, so the steps and the page show the same state.
export function ImportSetupStatus({ className }: { className?: string }) {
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
      <p role="status" className={cn('flex items-center gap-1.5 text-sm text-muted-foreground', className)}>
        <Loader2 aria-hidden className="size-4 animate-spin" />
        {t('onboarding.import_link.setting_up')}
      </p>
    )
  }
  if (finalizer.status !== 'failed') return null
  return (
    <div data-testid="import-setup-failed" className={cn('flex w-full flex-col items-start gap-1', className)}>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <p role="alert" className="text-sm text-destructive">
          {t(finalizer.rowsLanded ? 'onboarding.import_link.setup_failed' : 'onboarding.import_link.setup_failed_no_rows')}
        </p>
        <Button type="button" variant="outline" size="sm" className="max-sm:h-11" disabled={!online || retrying} onClick={retry}>
          {t('onboarding.import_link.retry_setup')}
        </Button>
      </div>
      {/* Complete setup stays allowed: it drops this import's setup, so the user is told before */}
      <p className="text-sm text-muted-foreground">{t('onboarding.import_link.setup_failed_consequence')}</p>
    </div>
  )
}

// Not offered on phones: the wizard is built for a wide screen and analytics showed no phone
// import completed (2026-12). Settings → Data keeps it for anyone who still wants it there.
export function ImportFileLink(props: ImportFileLinkProps) {
  return isPhone() ? null : <ImportFileLinkButton {...props} />
}

// The wizard finalises what it imported itself; the link only opens it. The step places it
// beside the heading on wide screens and under the intro on narrow ones, by the same check as
// here, and shows ImportSetupStatus under the intro itself.
function ImportFileLinkButton({ step, onImportResult }: ImportFileLinkProps) {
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
