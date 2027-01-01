import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import type { ImportRunDto, ImportSourceDto } from '@/api/dto/imports'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { useOnline } from '@/hooks/useOnline'
import { TransactionDatePicker } from '@/features/transactions/TransactionDatePicker'
import { apiErrorMessage } from '@/lib/apiError'
import { pluralPick } from '@/lib/plural'
import { formatDate, formatDateTime, parseUtcDateTime } from '@/lib/datetime'
import { useUpdateSourcePending, useUpdateSourceSyncInterval } from './queries'
import { DEFAULT_SYNC_INTERVAL_HOURS, syncStartDate } from './syncWindow'

// '' = the source's default window, computed during render so a new source
// (after a disconnect) starts from its own first-sync default
export function useSyncDate(source: ImportSourceDto | null) {
  const [picked, setPicked] = useState('')
  const [editing, setEditing] = useState(false)
  const reset = () => {
    setPicked('')
    setEditing(false)
  }
  return {
    startDate: picked || (source ? syncStartDate(source) : ''),
    editing,
    edit: () => setEditing(true),
    pick: setPicked,
    reset,
    // a failed run does not move the server's lastSyncedAt, so the window stays put
    synced: (run: ImportRunDto) => {
      if (source && run.status !== 'failed') {
        setPicked(syncStartDate({ ...source, lastSyncedAt: run.finishedAt || source.lastSyncedAt }))
        setEditing(false)
      }
    },
  }
}

export function SourceSyncCard({ name, source, date, syncing, disabled, onSync }: {
  name: string
  source: ImportSourceDto
  date: ReturnType<typeof useSyncDate>
  syncing: boolean
  disabled: boolean
  onSync: () => void
}) {
  const { t } = useTranslation()
  // an account mapped later than the others may have a longer past than the default window
  const untouched = source.cards.some((c) => c.state === 'mapped' && c.tapCount === 0)
  return (
    <div className="rounded-lg bg-econumo-card px-4 py-3 text-sm">
      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 border-b border-border pb-3">
        <h2 className="font-medium">{name}</h2>
        <span className="text-xs text-muted-foreground">
          {source.lastSyncedAt ? t('imports.simplefin.sync.last_synced', { date: formatDateTime(parseUtcDateTime(source.lastSyncedAt)) }) : t('imports.simplefin.sync.never')}
        </span>
      </div>
      <div className="flex flex-wrap items-center justify-between gap-3 pt-3">
        {/* after the first sync the default window is right for almost every sync,
            so the date hides behind Change, kept for re-pulling an older range */}
        {source.lastSyncedAt && !date.editing && !untouched ? (
          <span className="flex flex-wrap items-center gap-x-2 gap-y-1 text-muted-foreground">
            {t('imports.simplefin.sync.since', { date: date.startDate })}
            <button type="button" className="text-econumo-link underline-offset-2 hover:underline disabled:opacity-50" disabled={syncing} onClick={date.edit}>
              {t('imports.simplefin.sync.change')}
            </button>
          </span>
        ) : (
          <span className="flex items-center gap-2 text-muted-foreground">
            {t('imports.simplefin.sync.from')}
            <TransactionDatePicker
              value={date.startDate} onChange={(day) => date.pick(formatDate(day))}
              label={t('imports.simplefin.sync.from')} className="bg-background text-foreground max-sm:h-10" disabled={syncing}
            />
          </span>
        )}
        <Button type="button" className="h-10 max-sm:w-full" disabled={syncing || disabled} onClick={onSync}>
          {syncing ? t('imports.simplefin.sync.running') : t('imports.simplefin.sync.button')}
        </Button>
      </div>
    </div>
  )
}

const DAY = 24
const WEEK = 7 * DAY
const MONTH = 30 * DAY
const INTERVALS = [1, 3, 6, 12, DAY, WEEK, MONTH]

export function SyncIntervalSelect({ source }: { source: ImportSourceDto }) {
  const { t, i18n } = useTranslation()
  const online = useOnline()
  const update = useUpdateSourceSyncInterval()
  const hours = update.isPending ? update.variables.hours : source.syncIntervalHours ?? DEFAULT_SYNC_INTERVAL_HOURS
  const label = (h: number) => {
    switch (h) {
      case 1: return t('imports.simplefin.interval.hour')
      case DAY: return t('imports.simplefin.interval.day')
      case WEEK: return t('imports.simplefin.interval.week')
      case MONTH: return t('imports.simplefin.interval.month')
      default: return pluralPick(t('imports.simplefin.interval.hours'), h, i18n.language)
    }
  }
  // the server takes any number of hours
  const options = INTERVALS.includes(hours) ? INTERVALS : [...INTERVALS, hours].sort((a, b) => a - b)
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 rounded-lg bg-econumo-card px-4 py-3.5">
      <div className="flex min-w-0 flex-1 basis-56 flex-col gap-0.5">
        <label htmlFor="import-sync-interval" className="text-sm">{t('imports.simplefin.interval.label')}</label>
        <p id="import-sync-interval-note" className="text-xs text-muted-foreground">{t('imports.simplefin.interval.note')}</p>
      </div>
      <Select
        value={String(hours)} disabled={!online || update.isPending}
        onValueChange={(value) => update.mutate({ id: source.id, hours: Number(value) }, { onError: (err) => toast.error(apiErrorMessage(err)) })}
      >
        <SelectTrigger id="import-sync-interval" aria-describedby="import-sync-interval-note" className="bg-background max-sm:w-full"><SelectValue /></SelectTrigger>
        <SelectContent>{options.map((h) => <SelectItem key={h} value={String(h)}>{label(h)}</SelectItem>)}</SelectContent>
      </Select>
    </div>
  )
}

export function PendingSwitch({ source }: { source: ImportSourceDto }) {
  const { t } = useTranslation()
  const online = useOnline()
  const updatePending = useUpdateSourcePending()
  return (
    <div className="flex items-center justify-between gap-4 rounded-lg bg-econumo-card px-4 py-3.5">
      <div className="flex min-w-0 flex-col gap-0.5">
        <label htmlFor="import-pending-enabled" className="text-sm">{t('imports.simplefin.pending.label')}</label>
        <p id="import-pending-enabled-note" className="text-xs text-muted-foreground">{t('imports.simplefin.pending.note')}</p>
      </div>
      <Switch
        id="import-pending-enabled"
        aria-describedby="import-pending-enabled-note"
        checked={updatePending.isPending ? updatePending.variables.enabled : source.pendingEnabled !== false}
        disabled={!online || updatePending.isPending}
        onCheckedChange={(enabled) => updatePending.mutate({ id: source.id, enabled }, { onError: (err) => toast.error(apiErrorMessage(err)) })}
      />
    </div>
  )
}
