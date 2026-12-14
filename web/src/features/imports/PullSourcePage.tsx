import { useMemo, useState, type ReactNode } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { ChevronRight } from 'lucide-react'
import { Link } from 'react-router'
import { toast } from 'sonner'
import type { ImportCardDto, ImportSourceDto } from '@/api/dto/imports'
import { RouterPage } from '@/app/router-pages'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useOnline } from '@/hooks/useOnline'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { apiErrorMessage } from '@/lib/apiError'
import { formatDate, formatDateTime, parseDateTime } from '@/lib/datetime'
import { TransactionDatePicker } from '@/features/transactions/TransactionDatePicker'
import { ErrorRow } from './BridgeListStatus'
import { ImportCards } from './ImportCards'
import { ImportRunSummary } from './ImportRunSummary'
import { isBridgeProvider, type PullProviderDescriptor } from './providers'
import { PullSourceConnect } from './PullSourceConnect'
import { PullSourceUnlock } from './PullSourceUnlock'
import { pageSyncToast } from './syncMessage'
import { syncStartDate } from './syncWindow'
import { useImportKey } from './useImportKey'
import { usePullCredential } from './usePullCredential'
import { useDeleteImportSource, useExternalAccounts, useImportRuns, useImportSources, useSyncImportSource, useUpdateSourcePending } from './queries'

// The browser only offers WebCrypto (which encrypts the access URL) on a secure
// page, so a plain-http instance gets an explanation instead of a form that
// would fail on submit.
export function PullSourcePage({ descriptor, notice }: { descriptor: PullProviderDescriptor; notice?: ReactNode }) {
  const { t } = useTranslation()
  if (!window.isSecureContext) {
    return (
      <SettingsShell title={t('imports.simplefin.title', { name: descriptor.name })} backTo={RouterPage.SETTINGS}>
        <div className="mx-auto flex w-full max-w-xl flex-col gap-2">
          {notice}
          <p role="alert" className="rounded-lg bg-econumo-card px-4 py-3.5 text-sm text-muted-foreground">{t('imports.simplefin.insecure', { name: descriptor.name })}</p>
        </div>
      </SettingsShell>
    )
  }
  return <PullSourceSettings descriptor={descriptor} notice={notice} />
}

function PullSourceSettings({ descriptor, notice }: { descriptor: PullProviderDescriptor; notice?: ReactNode }) {
  const { t } = useTranslation()
  const name = descriptor.name
  const online = useOnline()
  const queryClient = useQueryClient()
  const sourcesQuery = useImportSources()
  const { data: sources = [], isPending: sourcesPending } = sourcesQuery
  const { state: keyState, refresh: refreshKey, retry: retryKey, remote: remoteKey } = useImportKey()
  // only network data counts: the local key read settles offline too
  const unavailableOffline = useUnavailableOffline(sourcesQuery, remoteKey)
  const source = sources.find((s) => s.provider === descriptor.provider) ?? null
  const credential = usePullCredential(source, keyState.status === 'unlocked' ? keyState.wrapped.wrappedDataKey : null)
  const { accessUrl, binding } = credential
  const [reconnecting, setReconnecting] = useState(false)
  // A source with no key on the server can only be reconnected. The form saves a new key before
  // the source, which turns the key state to locked mid-submit, so while the form holds (a submit
  // runs, or it saved a key) it stays mounted with its claimed URL and its error. Otherwise the
  // page follows the key state: a "no key" read from a stale cache gives way to Unlock.
  const [formHeld, setFormHeld] = useState(false)
  const forcedReconnect = credential.undecryptable || (source !== null && (keyState.status === 'none' || (formHeld && !reconnecting)))
  // '' = the source's default window, computed during render so a new source
  // (after a disconnect) starts from its own first-sync default
  const [pickedDate, setStartDate] = useState('')
  const startDate = pickedDate || (source ? syncStartDate(source) : '')
  const [editingDate, setEditingDate] = useState(false)
  const sync = useSyncImportSource()
  const disconnect = useDeleteImportSource({ handlesOwnErrors: true })
  const updatePending = useUpdateSourcePending()
  const [disconnectOpen, setDisconnectOpen] = useState(false)
  const { data: runs = [] } = useImportRuns(source?.id)
  const external = useExternalAccounts(source?.id ?? '', accessUrl && binding ? { accessUrl, binding } : null)

  // Bridge accounts merged over the server's mapping rows: an account the
  // bridge reports that no row exists for yet shows up unmapped. The server
  // knows no bank name for an account that was never mapped and names it by
  // its id, so the bank's name wins there.
  const cards: ImportCardDto[] = useMemo(() => {
    if (!source) {
      return []
    }
    const byId = new Map(source.cards.map((c) => [c.externalAccountId, c]))
    const merged = (external.data ?? []).map((a) => {
      const card = byId.get(a.externalAccountId)
      if (card) {
        // a mapping saved before the first sync stores no currency; the bank's is the one to show
        return {
          ...card,
          externalName: card.externalName === card.externalAccountId && a.externalName ? a.externalName : card.externalName,
          externalCurrency: card.externalCurrency || a.externalCurrency,
        }
      }
      return {
        externalAccountId: a.externalAccountId, externalName: a.externalName, externalCurrency: a.externalCurrency,
        state: a.state, accountId: a.accountId, queuedCount: 0, tapCount: 0, lastSeenAt: '',
      }
    })
    const seen = new Set(merged.map((c) => c.externalAccountId))
    return [...merged, ...source.cards.filter((c) => !seen.has(c.externalAccountId))]
  }, [source, external.data])

  const accountName = (externalAccountId: string) => cards.find((c) => c.externalAccountId === externalAccountId)?.externalName ?? ''
  const lastRun = runs[0]

  const runSync = () => {
    if (!source || !accessUrl || !binding) {
      return
    }
    sync.mutate({ sourceId: source.id, accessUrl, binding, startDate }, {
      onSuccess: (result) => {
        // a failed run does not move the server's lastSyncedAt, so the window stays put
        if (result.run.status !== 'failed') {
          setStartDate(syncStartDate({ ...source, lastSyncedAt: result.run.finishedAt || source.lastSyncedAt }))
          setEditingDate(false)
        }
        const msg = pageSyncToast(t, result.run, result.pendingCount ?? 0)
        if (msg) {
          toast[msg.tone](msg.text)
        }
      },
      onError: (err) => toast.error(apiErrorMessage(err)),
    })
  }

  // The saved source reaches the credential through the sources cache, and its
  // new ciphertext is a new binding, so the list is asked again under it. The
  // older lists are removed, not invalidated: a refetch now would still run
  // with the old URL. The local key is read again because the form may have
  // just stored a new one.
  const onConnected = (saved: ImportSourceDto) => {
    setReconnecting(false)
    setFormHeld(false)
    // the source may have gone elsewhere (another tab); a new one starts from its own default
    setStartDate('')
    setEditingDate(false)
    queryClient.removeQueries({ queryKey: ['importExternalAccounts', saved.id] })
    refreshKey()
  }

  const body = () => {
    if (keyState.status === 'error') {
      return <ErrorRow message={apiErrorMessage(remoteKey.error)} retry={retryKey} />
    }
    if (sourcesPending || keyState.status === 'loading') {
      if (unavailableOffline) {
        return <OfflineUnavailable />
      }
      return <p className="text-sm text-muted-foreground">{t('common.app.modal.loading.data_loading')}</p>
    }
    // a credential this key cannot decrypt, or no key at all, forces a reconnect with nothing to go back to
    if (!source || reconnecting || forcedReconnect) {
      return (
        <PullSourceConnect
          descriptor={descriptor} keyState={keyState} reconnect={Boolean(source)} onConnected={onConnected} onHold={setFormHeld}
          onCancel={source && reconnecting && !forcedReconnect ? () => {
            setReconnecting(false)
            setFormHeld(false)
          } : undefined}
          onDisconnect={source && forcedReconnect ? () => setDisconnectOpen(true) : undefined}
          disconnecting={disconnect.isPending}
        />
      )
    }
    if (keyState.status === 'locked') {
      return <PullSourceUnlock descriptor={descriptor} wrapped={keyState.wrapped} stale={keyState.stale} onUnlocked={refreshKey} onReconnect={() => setReconnecting(true)} />
    }
    return (
      <>
        <div className="rounded-lg bg-econumo-card px-4 py-3 text-sm">
          <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 border-b border-border pb-3">
            {/* a bridge goes by the name its operator gives it now; a SimpleFIN source keeps its own */}
            <h2 className="font-medium">{isBridgeProvider(descriptor.provider) ? name : source.name}</h2>
            <span className="text-xs text-muted-foreground">
              {source.lastSyncedAt ? t('imports.simplefin.sync.last_synced', { date: formatDateTime(parseDateTime(source.lastSyncedAt)) }) : t('imports.simplefin.sync.never')}
            </span>
          </div>
          <div className="flex flex-wrap items-center justify-between gap-3 pt-3">
            {/* after the first sync the default window is right for almost every sync,
                so the date hides behind Change, kept for re-pulling an older range */}
            {source.lastSyncedAt && !editingDate ? (
              <span className="flex flex-wrap items-center gap-x-2 gap-y-1 text-muted-foreground">
                {t('imports.simplefin.sync.since', { date: startDate })}
                <button type="button" className="text-econumo-link underline-offset-2 hover:underline disabled:opacity-50" disabled={sync.isPending} onClick={() => setEditingDate(true)}>
                  {t('imports.simplefin.sync.change')}
                </button>
              </span>
            ) : (
              <span className="flex items-center gap-2 text-muted-foreground">
                {t('imports.simplefin.sync.from')}
                <TransactionDatePicker
                  value={startDate} onChange={(day) => setStartDate(formatDate(day))}
                  label={t('imports.simplefin.sync.from')} className="bg-background text-foreground max-sm:h-10" disabled={sync.isPending}
                />
              </span>
            )}
            <Button type="button" className="h-10 max-sm:w-full" disabled={sync.isPending || disconnect.isPending || !accessUrl || !online} onClick={runSync}>
              {sync.isPending ? t('imports.simplefin.sync.running') : t('imports.simplefin.sync.button')}
            </Button>
          </div>
        </div>
        {lastRun ? <ImportRunSummary run={lastRun} sourceName={name} accountName={accountName} to={descriptor.run(lastRun.id)} /> : null}
        {lastRun ? (
          <Link
            to={descriptor.history}
            className="flex items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3 text-sm hover:bg-econumo-hover"
          >
            <span>{t('imports.runs.history_link')}</span>
            <ChevronRight className="size-4 text-muted-foreground" />
          </Link>
        ) : null}
        {external.isError ? <p role="alert" className="px-1 text-sm text-destructive">{apiErrorMessage(external.error)}</p> : null}
        <ImportCards source={source} cards={cards} variant="account" providerName={name} />
        {isBridgeProvider(descriptor.provider) ? (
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
        ) : null}
        <div className="flex flex-wrap justify-center gap-2 pt-4">
          <Button type="button" variant="ghost" disabled={!online || disconnect.isPending} onClick={() => setReconnecting(true)}>{t('imports.simplefin.unlock.reconnect')}</Button>
          <Button type="button" variant="ghost" className="text-destructive hover:text-destructive" disabled={!online || sync.isPending || disconnect.isPending} onClick={() => setDisconnectOpen(true)}>
            {t('imports.simplefin.disconnect_full', { name })}
          </Button>
        </div>
        <p className="px-1 pt-2 text-center text-xs text-muted-foreground">{t('imports.simplefin.disclaimer', { name })}</p>
      </>
    )
  }

  return (
    <SettingsShell title={t('imports.simplefin.title', { name })} backTo={RouterPage.SETTINGS}>
      <div className="mx-auto flex w-full max-w-xl flex-col gap-2">
        {notice}
        {body()}
      </div>
      <ConfirmDialog
        open={disconnectOpen && source !== null}
        onClose={() => setDisconnectOpen(false)}
        onConfirm={() => {
          if (disconnect.isPending || !source) {
            return
          }
          setDisconnectOpen(false)
          disconnect.mutate(source.id, {
            onSuccess: () => {
              setStartDate('')
              setEditingDate(false)
              setReconnecting(false)
              setFormHeld(false)
            },
            onError: (err) => toast.error(apiErrorMessage(err)),
          })
        }}
        title={t('imports.simplefin.disconnect_modal.title', { name })}
        question={t('imports.simplefin.disconnect_modal.question', { name })}
        confirmLabel={t('imports.simplefin.disconnect')}
        confirmDisabled={disconnect.isPending}
        cancelLabel={t('common.button.cancel.label')}
        destructive
      />
    </SettingsShell>
  )
}
