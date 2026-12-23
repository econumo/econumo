import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import type { ImportRunDto, ImportSourceDto } from '@/api/dto/imports'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { useOnline } from '@/hooks/useOnline'
import { TransactionDatePicker } from '@/features/transactions/TransactionDatePicker'
import { apiErrorMessage } from '@/lib/apiError'
import { formatDate, formatDateTime, parseDateTime } from '@/lib/datetime'
import { useUpdateSourcePending } from './queries'
import { syncStartDate } from './syncWindow'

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
  return (
    <div className="rounded-lg bg-econumo-card px-4 py-3 text-sm">
      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 border-b border-border pb-3">
        <h2 className="font-medium">{name}</h2>
        <span className="text-xs text-muted-foreground">
          {source.lastSyncedAt ? t('imports.simplefin.sync.last_synced', { date: formatDateTime(parseDateTime(source.lastSyncedAt)) }) : t('imports.simplefin.sync.never')}
        </span>
      </div>
      <div className="flex flex-wrap items-center justify-between gap-3 pt-3">
        {/* after the first sync the default window is right for almost every sync,
            so the date hides behind Change, kept for re-pulling an older range */}
        {source.lastSyncedAt && !date.editing ? (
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
