import { useEffect, useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { ChevronRight } from 'lucide-react'
import { Link, Navigate, useNavigate, useParams } from 'react-router'
import { toast } from 'sonner'
import { signOutBridge } from '@/api/imports'
import type { CallBridgeResultDto, EBridgeProvider, ExternalAccountDto, ImportSourceDto } from '@/api/dto/imports'
import { queryKeys } from '@/app/queryKeys'
import { RouterPage } from '@/app/router-pages'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { Button } from '@/components/ui/button'
import { useOnline } from '@/hooks/useOnline'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { apiErrorMessage } from '@/lib/apiError'
import { formatDate } from '@/lib/datetime'
import { METRICS, trackEvent } from '@/lib/metrics'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { ErrorRow } from '../BridgeListStatus'
import { ImportCards } from '../ImportCards'
import { ImportRunPage } from '../ImportRunPage'
import { ImportRunSummary } from '../ImportRunSummary'
import { bankDescriptor, institutionCrumbs, type SourceDescriptor } from '../providers'
import { PullSourceHistoryPage } from '../PullSourceHistoryPage'
import { useDeleteImportSource, useImportRuns, useImportSources } from '../queries'
import { afterFailedPullSync, afterPullSync, notePullSync } from '../sidebarSync'
import { mergeCards } from '../sourceCards'
import { PendingSwitch, SourceSyncCard, useSyncDate } from '../SourceSyncCard'
import { pageSyncToast } from '../syncMessage'
import { BridgeDialog } from './BridgeDialog'
import { connectionStore } from './connectionStore'
import { useBridgeSession } from './useBridgeSession'

type Screen = 'page' | 'history' | 'run'

export function InstitutionRoute({ screen }: { screen: Screen }) {
  const { t } = useTranslation()
  const { bridge = '', service = '' } = useParams()
  const provider = `ebridge:${bridge}:${service}` as EBridgeProvider
  const sources = useImportSources()
  const offline = useUnavailableOffline(sources)
  const source = sources.data?.find((s) => s.provider === provider)

  if (source) {
    const descriptor = bankDescriptor(provider, source.name)
    switch (screen) {
      case 'page':
        return <InstitutionPage key={source.id} source={source} provider={provider} descriptor={descriptor} />
      case 'history':
        return <PullSourceHistoryPage key={source.id} descriptor={descriptor} />
      case 'run':
        return <ImportRunPage key={source.id} descriptor={descriptor} />
    }
  }
  // a list restored from an earlier visit may predate the connection
  if (sources.data && !sources.isFetching && !sources.isError) {
    return <Navigate replace to={RouterPage.SETTINGS_INSTITUTIONS} />
  }
  return (
    <SettingsShell title={t('imports.institutions.title')} backTo={RouterPage.SETTINGS_INSTITUTIONS} crumbs={institutionCrumbs(t)}>
      <div className="mx-auto flex w-full max-w-xl flex-col gap-2">
        {offline ? <OfflineUnavailable /> : sources.isError ? (
          <ErrorRow message={apiErrorMessage(sources.error)} retry={() => void sources.refetch()} />
        ) : (
          <p className="text-sm text-muted-foreground">{t('common.app.modal.loading.data_loading')}</p>
        )}
      </div>
    </SettingsShell>
  )
}

// Whether this device holds the current sign-in; null while it is read.
function useSignedInHere(source: ImportSourceDto) {
  const [here, setHere] = useState<boolean | null>(null)
  const [reads, setReads] = useState(0)
  const { id, connectionId, lastRunAt } = source
  useEffect(() => {
    let mounted = true
    connectionStore.get(id).catch(() => null).then((copy) => {
      if (mounted) {
        setHere(copy !== null && copy.connection !== null && copy.connectionId === connectionId)
      }
    })
    return () => {
      mounted = false
    }
    // a sync in the background may have dropped the sign-in, and always leaves a run
  }, [id, connectionId, lastRunAt, reads])
  return { here, readAgain: () => setReads((n) => n + 1) }
}

function InstitutionPage({ source, provider, descriptor }: { source: ImportSourceDto; provider: EBridgeProvider; descriptor: SourceDescriptor }) {
  const { t } = useTranslation()
  const { name } = descriptor
  const online = useOnline()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const connectionId = source.connectionId ?? ''
  const { here, readAgain } = useSignedInHere(source)
  const date = useSyncDate(source)
  const session = useBridgeSession()
  const { data: runs = [] } = useImportRuns(source.id)
  // filled by a sign-in or a sync: asking the bank only to draw this page could send a code
  const { data: external } = useQuery<ExternalAccountDto[]>({ queryKey: queryKeys.importExternalAccounts(source.id, connectionId), enabled: false })
  const cards = useMemo(() => mergeCards(source, external), [source, external])
  const accountName = (externalAccountId: string) => cards.find((c) => c.externalAccountId === externalAccountId)?.externalName ?? ''
  const lastRun = runs[0]
  const [confirming, setConfirming] = useState<'sign-out' | 'disconnect' | null>(null)
  const disconnect = useDeleteImportSource({ handlesOwnErrors: true })
  const signOut = useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: () => signOutBridge(source.id),
    onSuccess: async (item) => {
      await connectionStore.remove(source.id).catch(() => undefined)
      queryClient.setQueryData<ImportSourceDto[]>(queryKeys.importSources, (prev) => prev?.map((s) => (s.id === item.id ? item : s)))
      trackEvent(METRICS.BRIDGE_SIGN_OUT)
      readAgain()
    },
    onError: (err) => toast.error(apiErrorMessage(err)),
  })
  const busy = session.running || signOut.isPending || disconnect.isPending

  const onAccounts = (answer: CallBridgeResultDto) => {
    readAgain()
    if (!answer.run) {
      queryClient.setQueryData(queryKeys.importExternalAccounts(source.id, connectionId), answer.accounts)
      void queryClient.invalidateQueries({ queryKey: queryKeys.importSources })
      return
    }
    afterPullSync(queryClient, source.id, connectionId, { run: answer.run, accounts: answer.accounts, pendingCount: answer.pendingCount }, 'settings')
    date.synced(answer.run)
    const msg = pageSyncToast(t, answer.run, answer.pendingCount)
    if (msg) {
      toast[msg.tone](msg.text)
    }
  }
  const start = (period?: { startDate: string; endDate: string }) =>
    void session.start({
      provider, name, period,
      source: { sourceId: source.id, connectionId },
      onAccounts,
      onFailed: () => {
        readAgain()
        if (period) {
          notePullSync(source.id)
        }
        afterFailedPullSync(queryClient)
      },
    })

  return (
    <SettingsShell title={name} backTo={RouterPage.SETTINGS_INSTITUTIONS} crumbs={institutionCrumbs(t)}>
      <div className="mx-auto flex w-full max-w-xl flex-col gap-2">
        {window.isSecureContext ? null : <p role="alert" className="rounded-lg bg-econumo-card px-4 py-3.5 text-sm text-muted-foreground">{t('imports.institutions.insecure')}</p>}
        {here === false ? (
          <div className="flex flex-col gap-3 rounded-lg bg-econumo-card px-4 py-4 text-sm">
            <p>{t('imports.institutions.device_text', { name })}</p>
            <Button type="button" className="h-11" disabled={!online || busy || !window.isSecureContext} onClick={() => start()}>{t('imports.institutions.device_button')}</Button>
          </div>
        ) : null}
        {here ? (
          <SourceSyncCard
            name={name} source={source} date={date} syncing={session.running} disabled={!online || busy || !window.isSecureContext}
            onSync={() => start({ startDate: date.startDate, endDate: formatDate(new Date()) })}
          />
        ) : null}
        {lastRun ? <ImportRunSummary run={lastRun} sourceName={name} accountName={accountName} to={descriptor.run(lastRun.id)} /> : null}
        {lastRun ? (
          <Link to={descriptor.history} className="flex items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3 text-sm hover:bg-econumo-hover">
            <span>{t('imports.runs.history_link')}</span>
            <ChevronRight className="size-4 text-muted-foreground" />
          </Link>
        ) : null}
        <ImportCards source={source} cards={cards} variant="account" providerName={name} />
        <PendingSwitch source={source} />
        <div className="flex flex-wrap justify-center gap-2 pt-4">
          <Button type="button" variant="ghost" disabled={!online || busy} onClick={() => setConfirming('sign-out')}>{t('imports.institutions.sign_out.button')}</Button>
          <Button type="button" variant="ghost" className="text-destructive hover:text-destructive" disabled={!online || busy} onClick={() => setConfirming('disconnect')}>
            {t('imports.simplefin.disconnect_full', { name })}
          </Button>
        </div>
        <p className="px-1 pt-2 text-center text-xs text-muted-foreground">{t('imports.institutions.disclaimer', { name })}</p>
      </div>
      <BridgeDialog view={session.view} onClose={session.stop} />
      <ConfirmDialog
        open={confirming === 'sign-out'}
        onClose={() => setConfirming(null)}
        onConfirm={() => {
          setConfirming(null)
          signOut.mutate()
        }}
        title={t('imports.institutions.sign_out.title', { name })}
        question={t('imports.institutions.sign_out.question', { name })}
        confirmLabel={t('imports.institutions.sign_out.confirm')}
        cancelLabel={t('common.button.cancel.label')}
      />
      <ConfirmDialog
        open={confirming === 'disconnect'}
        onClose={() => setConfirming(null)}
        onConfirm={() => {
          setConfirming(null)
          disconnect.mutate(source.id, {
            onSuccess: () => {
              void connectionStore.remove(source.id).catch(() => undefined)
              void navigate(RouterPage.SETTINGS_INSTITUTIONS, { replace: true })
            },
            onError: (err) => toast.error(apiErrorMessage(err)),
          })
        }}
        title={t('imports.simplefin.disconnect_modal.title', { name })}
        question={t('imports.simplefin.disconnect_modal.question', { name })}
        confirmLabel={t('imports.simplefin.disconnect')}
        cancelLabel={t('common.button.cancel.label')}
        destructive
      />
    </SettingsShell>
  )
}
