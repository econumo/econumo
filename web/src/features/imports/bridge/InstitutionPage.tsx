import { useMemo, useState } from 'react'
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
import { useBankAccountName } from '../useBankAccountName'
import { ErrorRow } from '../BridgeListStatus'
import { ImportCards } from '../ImportCards'
import { ImportRunPage } from '../ImportRunPage'
import { ImportRunSummary } from '../ImportRunSummary'
import { bankDescriptor, institutionCrumbs, isEBridgeProvider, type SourceDescriptor } from '../providers'
import { PullSourceHistoryPage } from '../PullSourceHistoryPage'
import { useDeleteImportSource, useImportRuns, useImportSources } from '../queries'
import { afterFailedPullSync, afterPullSync, notePullSync } from '../sidebarSync'
import { mergeCards } from '../sourceCards'
import { PendingSwitch, SourceSyncCard, useSyncDate } from '../SourceSyncCard'
import { pageSyncToast } from '../syncMessage'
import { useImportKey } from '../useImportKey'
import { BridgeDialog } from './BridgeDialog'
import { PassphraseStep } from './PassphraseStep'
import { sessionMarks } from './sessionMarks'
import { useBridgeSession } from './useBridgeSession'

type Screen = 'page' | 'history' | 'run'

export function InstitutionRoute({ screen }: { screen: Screen }) {
  const { t } = useTranslation()
  const { source: sourceId = '' } = useParams()
  const sources = useImportSources()
  const offline = useUnavailableOffline(sources)
  const source = sources.data?.find((s) => s.id === sourceId)

  if (source && isEBridgeProvider(source.provider)) {
    const { provider } = source
    const descriptor = bankDescriptor({ ...source, provider })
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

function InstitutionPage({ source, provider, descriptor }: { source: ImportSourceDto; provider: EBridgeProvider; descriptor: SourceDescriptor }) {
  const { t } = useTranslation()
  const { name } = descriptor
  const online = useOnline()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const connectionId = source.connectionId ?? ''
  const { state: key, retry: retryKey } = useImportKey()
  const secure = window.isSecureContext
  const date = useSyncDate(source)
  const session = useBridgeSession()
  const { data: runs = [] } = useImportRuns(source.id)
  // filled by a sign-in or a sync: asking the bank only to draw this page could send a code
  const { data: external } = useQuery<ExternalAccountDto[]>({ queryKey: queryKeys.importExternalAccounts(source.id, connectionId), enabled: false })
  const cards = useMemo(() => mergeCards(source, external), [source, external])
  const bankName = useBankAccountName()
  const accountName = (externalAccountId: string) => bankName({ id: source.id, cards }, externalAccountId)
  const lastRun = runs[0]
  const [confirming, setConfirming] = useState<'sign-out' | 'disconnect' | null>(null)
  const disconnect = useDeleteImportSource({ handlesOwnErrors: true })
  const signOut = useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: () => signOutBridge(source.id),
    onSuccess: (item) => {
      sessionMarks.remove(source.id)
      queryClient.setQueryData<ImportSourceDto[]>(queryKeys.importSources, (prev) => prev?.map((s) => (s.id === item.id ? item : s)))
      trackEvent(METRICS.BRIDGE_SIGN_OUT)
    },
    onError: (err) => toast.error(apiErrorMessage(err)),
  })
  const busy = session.running || signOut.isPending || disconnect.isPending

  const onAccounts = (answer: CallBridgeResultDto, _sourceId: string, current: string) => {
    if (!answer.run) {
      queryClient.setQueryData(queryKeys.importExternalAccounts(source.id, current), answer.accounts)
      void queryClient.invalidateQueries({ queryKey: queryKeys.importSources })
      return
    }
    afterPullSync(queryClient, source.id, current, { run: answer.run, accounts: answer.accounts, pendingCount: answer.pendingCount }, 'settings')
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
        if (period) {
          notePullSync(source.id)
        }
        afterFailedPullSync(queryClient)
      },
    })

  return (
    <SettingsShell title={name} backTo={RouterPage.SETTINGS_INSTITUTIONS} crumbs={institutionCrumbs(t)}>
      <div className="mx-auto flex w-full max-w-xl flex-col gap-2">
        {source.via ? <p className="px-1 text-sm text-muted-foreground">{t('imports.institutions.via', { name: source.via })}</p> : null}
        {secure ? null : <p role="alert" className="rounded-lg bg-econumo-card px-4 py-3.5 text-sm text-muted-foreground">{t('imports.institutions.insecure')}</p>}
        {!source.connected ? (
          <div className="flex flex-col gap-3 rounded-lg bg-econumo-card px-4 py-4 text-sm">
            <p>{t('imports.institutions.signed_out', { name })}</p>
            <Button type="button" className="h-11" disabled={!online || busy || !secure} onClick={() => start()}>{t('imports.institutions.sign_in')}</Button>
          </div>
        ) : key.status === 'error' ? (
          <ErrorRow message={t('common.app.error')} retry={retryKey} />
        ) : key.status === 'locked' && secure ? (
          <div className="rounded-lg bg-econumo-card px-4 py-4">
            <PassphraseStep key={key.wrapped.revision} wrapped={key.wrapped} stale={key.stale} onCard onDone={() => {}} />
          </div>
        ) : key.status === 'loading' ? null : (
          <SourceSyncCard
            name={name} source={source} date={date} syncing={session.running} disabled={!online || busy || !secure}
            onSync={() => start({ startDate: date.startDate, endDate: formatDate(new Date()) })}
          />
        )}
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
              sessionMarks.remove(source.id)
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
