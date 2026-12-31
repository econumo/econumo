import { useMemo, useState, type ReactNode } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { ChevronRight } from 'lucide-react'
import { Link } from 'react-router'
import { toast } from 'sonner'
import type { ImportSourceDto } from '@/api/dto/imports'
import { RouterPage } from '@/app/router-pages'
import { Button } from '@/components/ui/button'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useOnline } from '@/hooks/useOnline'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { apiErrorMessage } from '@/lib/apiError'
import { useBankAccountName } from './useBankAccountName'
import { ErrorRow } from './BridgeListStatus'
import { ImportCards } from './ImportCards'
import { ImportRunSummary } from './ImportRunSummary'
import { institutionCrumbs, isBridgeProvider, providerTitle, type PullProviderDescriptor } from './providers'
import { PullSourceConnect } from './PullSourceConnect'
import { PullSourceUnlock } from './PullSourceUnlock'
import { PendingSwitch, SourceSyncCard, useSyncDate } from './SourceSyncCard'
import { mergeCards } from './sourceCards'
import { pageSyncToast } from './syncMessage'
import { useImportKey } from './useImportKey'
import { usePullCredential } from './usePullCredential'
import { useDeleteImportSource, useExternalAccounts, useImportRuns, useImportSources, useSyncImportSource } from './queries'

// The browser only offers WebCrypto (which encrypts the access URL) on a secure
// page, so a plain-http instance gets an explanation instead of a form that
// would fail on submit.
export function PullSourcePage({ descriptor, notice }: { descriptor: PullProviderDescriptor; notice?: ReactNode }) {
  const { t } = useTranslation()
  if (!window.isSecureContext) {
    return (
      <SettingsShell title={providerTitle(t, descriptor)} backTo={RouterPage.SETTINGS_INSTITUTIONS} crumbs={institutionCrumbs(t)}>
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
  const date = useSyncDate(source)
  const sync = useSyncImportSource()
  const disconnect = useDeleteImportSource({ handlesOwnErrors: true })
  const [disconnectOpen, setDisconnectOpen] = useState(false)
  const { data: runs = [] } = useImportRuns(source?.id)
  const external = useExternalAccounts(source?.id ?? '', accessUrl && binding ? { accessUrl, binding } : null)

  const cards = useMemo(() => mergeCards(source, external.data), [source, external.data])

  const bankName = useBankAccountName()
  const accountName = (externalAccountId: string) => bankName(source && { id: source.id, cards }, externalAccountId)
  const lastRun = runs[0]

  const runSync = () => {
    if (!source || !accessUrl || !binding) {
      return
    }
    sync.mutate({ sourceId: source.id, accessUrl, binding, startDate: date.startDate }, {
      onSuccess: (result) => {
        date.synced(result.run)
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
    date.reset()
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
        {/* a bridge goes by the name its operator gives it now; a SimpleFIN source keeps its own */}
        <SourceSyncCard
          name={isBridgeProvider(descriptor.provider) ? name : source.name} source={source} date={date}
          syncing={sync.isPending} disabled={disconnect.isPending || !accessUrl || !online} onSync={runSync}
        />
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
        {isBridgeProvider(descriptor.provider) ? <PendingSwitch source={source} /> : null}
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
    <SettingsShell title={providerTitle(t, descriptor)} backTo={RouterPage.SETTINGS_INSTITUTIONS} crumbs={institutionCrumbs(t)}>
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
              date.reset()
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
