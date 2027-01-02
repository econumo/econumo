import { useTranslation } from 'react-i18next'
import { ChevronRight } from 'lucide-react'
import { Link } from 'react-router'
import type { ImportRunDto } from '@/api/dto/imports'
import { formatDateTime, parseUtcDateTime } from '@/lib/datetime'
import { cn } from '@/lib/utils'
import { pastRunErrorMessage, runErrorMessage } from './runErrors'

// Matches the tone palette ImportResultDialog already uses for the same
// import-outcome concept (success/partial/failure) — no dedicated
// "econumo-green"/"econumo-yellow" tokens exist in index.css.
const STATUS_CLASS: Record<ImportRunDto['status'], string> = {
  running: 'text-muted-foreground',
  completed: 'text-income',
  partial: 'text-amber-700 dark:text-amber-300',
  failed: 'text-destructive',
}

type RunProps = { run: ImportRunDto; sourceName: string; accountName?: (externalAccountId: string) => string }

function RunErrors({ run, sourceName, accountName, past = false }: RunProps & { past?: boolean }) {
  const { t } = useTranslation()
  // past: the run is shown as history (its list or its own page), so a failed run's reason is told
  // as what happened during it rather than what to do now
  const message = past && run.status === 'failed' ? pastRunErrorMessage : runErrorMessage
  return (
    <>
      {run.errors.map((e, i) => (
        <div key={i} className="text-xs text-destructive">
          {e.externalAccountId ? `${accountName?.(e.externalAccountId) || e.externalAccountId}: ` : ''}{message(t, e, sourceName)}
        </div>
      ))}
      {run.status === 'failed' && run.errors.length === 0 ? <div className="text-xs text-destructive">{t('imports.runs.failed_no_reason')}</div> : null}
    </>
  )
}

function RunDetails({ run, sourceName, accountName, past = false }: RunProps & { past?: boolean }) {
  const { t } = useTranslation()
  return (
    <>
      <div className="flex items-center justify-between gap-2">
        <span className={cn('font-medium', STATUS_CLASS[run.status])}>{t(`imports.runs.status.${run.status}`)}</span>
        <span className="text-xs text-muted-foreground">{formatDateTime(parseUtcDateTime(run.startedAt))}</span>
      </div>
      <div className="text-xs text-muted-foreground">
        {t('imports.runs.counts', {
          imported: run.importedCount, matched: run.matchedCount, updated: run.amountsUpdatedCount,
          queued: run.queuedCount, skipped: run.skippedCount, failed: run.failedCount,
        })}
      </div>
      <RunErrors run={run} sourceName={sourceName} accountName={accountName} past={past} />
    </>
  )
}

export function ImportRunSummary({ to, ...details }: RunProps & { to?: string; past?: boolean }) {
  const content = <div className="flex flex-col gap-1 rounded-lg bg-econumo-card px-4 py-3.5 text-sm"><RunDetails {...details} /></div>
  return to ? <Link to={to} className="block rounded-lg hover:bg-econumo-hover">{content}</Link> : content
}

/** What a source's last sync did, in a line or two; the run's own page has every count. */
export function LastRunOutcome({ run, sourceName, accountName }: RunProps) {
  const { t } = useTranslation()
  // The line lists its counts between middle dots, in every language: only those above zero stay.
  const values: Record<string, number> = {
    imported: run.importedCount, matched: run.matchedCount, updated: run.amountsUpdatedCount,
    queued: run.queuedCount, skipped: run.skippedCount, failed: run.failedCount,
  }
  const line = t('imports.runs.counts', Object.fromEntries(Object.keys(values).map((key) => [key, `{${key}}`])))
  const counts = line.split(' · ')
    .filter((part) => (values[/\{(\w+)\}/.exec(part)?.[1] ?? ''] ?? 0) > 0)
    .map((part) => part.replace(/\{(\w+)\}/, (_, key: string) => String(values[key])))
    .join(' · ')
  return (
    <div className="flex flex-col gap-0.5 text-xs text-muted-foreground">
      {/* the time of the last sync above is that of the last one that worked */}
      {run.status === 'failed' ? <p className={STATUS_CLASS.failed}>{t('imports.runs.status.failed')} · {formatDateTime(parseUtcDateTime(run.startedAt))}</p> : null}
      {run.status === 'partial' || run.status === 'running' ? <p className={STATUS_CLASS[run.status]}>{t(`imports.runs.status.${run.status}`)}</p> : null}
      {counts || run.status === 'completed' ? <p>{counts || t('imports.runs.nothing_new')}</p> : null}
      <RunErrors run={run} sourceName={sourceName} accountName={accountName} />
    </div>
  )
}

/** The way to a source's import history: the last row of its sync card, or a card of its own. */
export function ImportHistoryLink({ to, footer = false }: { to: string; footer?: boolean }) {
  const { t } = useTranslation()
  return (
    <Link
      to={to}
      className={cn('flex min-h-11 items-center justify-between gap-3 bg-econumo-card px-4 text-sm hover:bg-econumo-hover', footer ? 'rounded-b-lg border-t border-border' : 'rounded-lg')}
    >
      {t('imports.runs.history_link')}
      <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden />
    </Link>
  )
}
