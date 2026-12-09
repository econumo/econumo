import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import type { ImportRunDto } from '@/api/dto/imports'
import { formatDateTime, parseDateTime } from '@/lib/datetime'
import { cn } from '@/lib/utils'
import { runErrorMessage } from './runErrors'

// Matches the tone palette ImportResultDialog already uses for the same
// import-outcome concept (success/partial/failure) — no dedicated
// "econumo-green"/"econumo-yellow" tokens exist in index.css.
const STATUS_CLASS: Record<ImportRunDto['status'], string> = {
  running: 'text-muted-foreground',
  completed: 'text-income',
  partial: 'text-amber-700 dark:text-amber-300',
  failed: 'text-destructive',
}

export function ImportRunSummary({ run, sourceName, accountName, to }: { run: ImportRunDto; sourceName: string; accountName?: (externalAccountId: string) => string; to?: string }) {
  const { t } = useTranslation()
  const content = (
    <div className="flex flex-col gap-1 rounded-lg bg-econumo-card px-4 py-3.5 text-sm">
      <div className="flex items-center justify-between gap-2">
        <span className={cn('font-medium', STATUS_CLASS[run.status])}>{t(`imports.runs.status.${run.status}`)}</span>
        <span className="text-xs text-muted-foreground">{formatDateTime(parseDateTime(run.startedAt))}</span>
      </div>
      <div className="text-xs text-muted-foreground">
        {t('imports.runs.counts', {
          imported: run.importedCount, matched: run.matchedCount, updated: run.amountsUpdatedCount,
          queued: run.queuedCount, skipped: run.skippedCount, failed: run.failedCount,
        })}
      </div>
      {run.errors.map((e, i) => (
        <div key={i} className="text-xs text-destructive">
          {e.externalAccountId ? `${accountName?.(e.externalAccountId) || e.externalAccountId}: ` : ''}{runErrorMessage(t, e, sourceName)}
        </div>
      ))}
      {run.status === 'failed' && run.errors.length === 0 ? <div className="text-xs text-destructive">{t('imports.runs.failed_no_reason')}</div> : null}
    </div>
  )
  return to ? <Link to={to} className="block rounded-lg hover:bg-econumo-hover">{content}</Link> : content
}
