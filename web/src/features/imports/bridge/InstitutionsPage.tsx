import { useState, type ReactNode } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { ChevronRight, ExternalLink } from 'lucide-react'
import { Link, useNavigate } from 'react-router'
import { toast } from 'sonner'
import type { BankSearchItemDto, CallBridgeResultDto, ImportSourceDto } from '@/api/dto/imports'
import { queryKeys } from '@/app/queryKeys'
import { RouterPage } from '@/app/router-pages'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { SearchInput } from '@/components/SearchInput'
import { Button } from '@/components/ui/button'
import { useOnline } from '@/hooks/useOnline'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { isSyncProblem } from '@/features/inbox/useInbox'
import { apiErrorMessage } from '@/lib/apiError'
import { isSimpleFINImportEnabled } from '@/lib/config'
import { formatDateTime, parseDateTime } from '@/lib/datetime'
import { METRICS, trackEvent } from '@/lib/metrics'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { matchRank } from '@/lib/search'
import { useBridgeListFailed } from '../bridgeGate'
import { BridgeListError, ErrorRow } from '../BridgeListStatus'
import { bankDescriptor, bridgeDescriptor, isBankProvider, providerTitle, simplefinDescriptor, sourceDescriptor, sourceDisplayName } from '../providers'
import { useImportSources } from '../queries'
import { useBridges } from '../useBridges'
import { BridgeDialog } from './BridgeDialog'
import { useBankSearch, useBridgeServices } from './useBankSearch'
import { useBridgeSession } from './useBridgeSession'

const rowClass = 'flex w-full items-center gap-3 rounded-lg bg-econumo-card px-4 py-3 text-left text-sm hover:bg-econumo-hover disabled:cursor-default disabled:opacity-60 disabled:hover:bg-econumo-card'

function RowBody({ name, sub, logo, problem = false }: { name: string; sub?: string; logo?: string; problem?: boolean }) {
  return (
    <>
      <span aria-hidden="true" className="flex size-10 shrink-0 items-center justify-center overflow-hidden rounded-lg bg-background text-base text-muted-foreground">
        {logo ? <img src={logo} alt="" className="size-full object-contain" /> : ([...name][0] ?? '').toUpperCase()}
      </span>
      <span className="min-w-0 flex-1">
        <span className="block truncate">{name}</span>
        {sub ? <span className={`block truncate text-xs ${problem ? 'text-destructive' : 'text-muted-foreground'}`}>{sub}</span> : null}
      </span>
      <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
    </>
  )
}

function Section({ id, title, children }: { id: string; title: string; children: ReactNode }) {
  return (
    <section aria-labelledby={id} className="flex flex-col gap-2">
      <h2 id={id} className="px-1 pt-2 text-xs text-muted-foreground uppercase">{title}</h2>
      {children}
    </section>
  )
}

export function InstitutionsPage() {
  const { t } = useTranslation()
  const online = useOnline()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const sourcesQuery = useImportSources()
  const sources = (sourcesQuery.data ?? []).filter((s) => isBankProvider(s.provider))
  const { bridges, query: bridgeQuery, refetch: refetchBridges } = useBridges()
  const bridgesFailed = useBridgeListFailed(bridgeQuery)
  const services = useBridgeServices()
  const servicesFailed = useBridgeListFailed(services)
  const unavailableOffline = useUnavailableOffline(sourcesQuery)
  const [text, setText] = useState('')
  const search = useBankSearch(text)
  const [via, setVia] = useState<BankSearchItemDto | null>(null)
  const session = useBridgeSession()
  const secure = window.isSecureContext

  const logos = new Map((services.data?.items ?? []).map((i) => [i.provider as string, i.logo]))
  const connected = sources.flatMap((source) => {
    const descriptor = sourceDescriptor(source, bridges)
    return descriptor ? [{ source, page: descriptor.page, name: sourceDisplayName(t, source, descriptor) }] : []
  })
  const isConnected = (provider: string) => sources.some((s) => s.provider === provider)

  const query = text.trim()
  // SimpleFIN and the bridges with a page of their own have no list of banks: they go by name
  const byName = [...(isSimpleFINImportEnabled() ? [simplefinDescriptor] : []), ...bridges.map(bridgeDescriptor)]
    .filter((d) => !isConnected(d.provider) && matchRank(d.name, query) !== null)
  const found = query === '' ? (services.data?.items ?? []).filter((i) => i.connectedSourceId === '') : search.items
  const links = query === '' ? [] : (services.data?.links ?? [])
  const nothing = query !== '' && !search.searching && !search.failed && byName.length + found.length === 0

  const status = (source: ImportSourceDto) => {
    if (isSyncProblem(source)) {
      return t('imports.institutions.sync_problem')
    }
    return source.lastSyncedAt ? t('imports.simplefin.sync.last_synced', { date: formatDateTime(parseDateTime(source.lastSyncedAt)) }) : t('imports.simplefin.sync.never')
  }

  const connect = (item: BankSearchItemDto) => {
    setVia(null)
    const name = item.via || item.name
    void session.start({
      provider: item.provider,
      name,
      onAccounts: (answer: CallBridgeResultDto, sourceId, connectionId, closed) => {
        queryClient.setQueryData(queryKeys.importExternalAccounts(sourceId, connectionId), answer.accounts)
        trackEvent(METRICS.BRIDGE_CONNECT)
        // the page of the connection opens only once the list has it
        void queryClient.invalidateQueries({ queryKey: queryKeys.importSources }).then(() => {
          void queryClient.invalidateQueries({ queryKey: queryKeys.bridgeServices })
          if (closed) {
            return
          }
          toast.success(t('imports.institutions.connected_toast', { name }))
          void navigate(bankDescriptor(item.provider, name).page)
        })
      },
    })
  }
  const choose = (item: BankSearchItemDto) => {
    if (item.via && item.signupUrl) { // only then the user needs an account there
      setVia(item)
    } else if (item.connectedSourceId) {
      void navigate(bankDescriptor(item.provider, item.via || item.name).page)
    } else {
      connect(item)
    }
  }

  return (
    <SettingsShell title={t('imports.institutions.title')} backTo={RouterPage.SETTINGS}>
      <div className="mx-auto flex w-full max-w-xl flex-col gap-2">
        {unavailableOffline ? <OfflineUnavailable compact /> : null}
        {sourcesQuery.isError && !unavailableOffline ? <ErrorRow message={apiErrorMessage(sourcesQuery.error)} retry={() => void sourcesQuery.refetch()} /> : null}
        {connected.length > 0 ? (
          <Section id="institutions-connected" title={t('imports.institutions.connected')}>
            {connected.map(({ source, page, name }) => (
              <Link key={source.id} to={page} className={rowClass}>
                <RowBody name={name} logo={logos.get(source.provider)} sub={status(source)} problem={isSyncProblem(source)} />
              </Link>
            ))}
          </Section>
        ) : null}

        <Section id="institutions-connect" title={t('imports.institutions.connect')}>
          {secure ? null : <p role="alert" className="rounded-lg bg-econumo-card px-4 py-3.5 text-sm text-muted-foreground">{t('imports.institutions.insecure')}</p>}
          <SearchInput
            value={text} onChange={(e) => setText(e.target.value)} onClear={() => setText('')} disabled={!online} maxLength={100}
            aria-label={t('imports.institutions.connect')} placeholder={t('imports.institutions.search_placeholder')} autoComplete="off" className="h-11"
          />
          <ul className="flex flex-col gap-2">
            {byName.map((d) => (
              <li key={d.provider}>
                <Link to={d.page} className={rowClass}><RowBody name={providerTitle(t, d)} /></Link>
              </li>
            ))}
            {found.map((item) => (
              <li key={`${item.provider} ${item.via} ${item.name}`}>
                <button type="button" className={rowClass} disabled={!online || !secure || item.needsNewerVersion || session.running} onClick={() => choose(item)}>
                  <RowBody name={item.name} logo={item.logo} sub={item.needsNewerVersion ? t('imports.institutions.update_needed') : item.via ? t('imports.institutions.via', { name: item.via }) : undefined} />
                </button>
              </li>
            ))}
          </ul>
          <p role="status" className="px-1 text-sm text-muted-foreground empty:hidden">
            {query !== '' && search.searching ? t('imports.institutions.searching') : nothing ? t('imports.institutions.nothing_found') : null}
          </p>
          {query !== '' && search.failed ? <p role="alert" className="px-1 text-sm text-destructive">{t('imports.institutions.search_failed')}</p> : null}
          {online && (bridgesFailed || servicesFailed) ? (
            <BridgeListError
              retry={() => {
                if (bridgesFailed) refetchBridges()
                if (servicesFailed) void services.refetch()
              }}
            />
          ) : null}
          {links.length > 0 ? (
            <p className="flex flex-wrap gap-x-3 gap-y-1 px-1 pt-1 text-sm text-muted-foreground">
              {t('imports.institutions.not_here')}
              {links.map((link) => (
                <a key={link.url} href={link.url} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-econumo-link underline-offset-2 hover:underline">
                  {t('imports.institutions.check_site', { name: link.name })}
                  <ExternalLink className="size-3.5" />
                </a>
              ))}
            </p>
          ) : null}
        </Section>
      </div>

      <ResponsiveDialog open={via !== null} onOpenChange={(open) => !open && setVia(null)} title={via?.name ?? ''}>
        {via ? (
          <div className="flex flex-col gap-3">
            <p className="text-sm">{t(via.connectedSourceId ? 'imports.institutions.via_dialog.connected_text' : 'imports.institutions.via_dialog.text', { bank: via.name, name: via.via })}</p>
            {!via.connectedSourceId ? (
              <a href={via.signupUrl} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1.5 self-start text-sm text-econumo-link underline-offset-2 hover:underline">
                {t('imports.institutions.via_dialog.signup', { name: via.via })}
                <ExternalLink className="size-3.5" />
              </a>
            ) : null}
            <div className={dialogActionsClass}>
              <Button type="button" variant="secondary" onClick={() => setVia(null)}>{t('common.button.cancel.label')}</Button>
              {via.connectedSourceId ? (
                <Button type="button" onClick={() => void navigate(bankDescriptor(via.provider, via.via).page)}>{t('imports.institutions.via_dialog.open', { name: via.via })}</Button>
              ) : (
                <Button type="button" disabled={!online} onClick={() => connect(via)}>{t('imports.institutions.question.continue')}</Button>
              )}
            </div>
          </div>
        ) : null}
      </ResponsiveDialog>
      <BridgeDialog view={session.view} onClose={session.stop} />
    </SettingsShell>
  )
}
