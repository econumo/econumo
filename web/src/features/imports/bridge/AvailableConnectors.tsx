import { useState, type ReactElement, type ReactNode } from 'react'
import { useIsRestoring, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { ExternalLink } from 'lucide-react'
import { Link, useNavigate } from 'react-router'
import { toast } from 'sonner'
import type { BankSearchItemDto, CallBridgeResultDto, ImportSourceDto } from '@/api/dto/imports'
import { queryKeys } from '@/app/queryKeys'
import { RouterPage } from '@/app/router-pages'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { SearchInput } from '@/components/SearchInput'
import { Button } from '@/components/ui/button'
import { useOnline } from '@/hooks/useOnline'
import { isAppleWalletImportEnabled } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'
import { matchRank } from '@/lib/search'
import { useBridgeListFailed } from '../bridgeGate'
import { BridgeListError } from '../BridgeListStatus'
import { bankDescriptor, bridgeDescriptor, providerTitle, viaNames } from '../providers'
import { useImportSources } from '../queries'
import { useBridges } from '../useBridges'
import { BridgeDialog } from './BridgeDialog'
import { connectorRowClass, ConnectorRowBody, connectorTileClass, ConnectorTileBody, useCountriesText, walletIcon } from './ConnectorRow'
import { useBankSearch, useBridgeServices } from './useBankSearch'
import { useBridgeSession } from './useBridgeSession'
import { firstTry } from './useOfferedBanks'

// More tiles than this scroll sideways on a phone. The widths leave a part of the next one in sight,
// which says that there are more (two and a part on the narrowest phones); the padding keeps the focus ring from being cut off.
const IN_A_ROW = 3
const sidewaysClass = 'grid gap-2 md:grid-cols-3 max-md:-m-1 max-md:snap-x max-md:scroll-px-1 max-md:auto-cols-[calc((100%-1.5rem)/3.35)] max-[22.4rem]:auto-cols-[calc((100%-1rem)/2.35)] max-md:grid-flow-col max-md:overflow-x-auto max-md:overscroll-x-contain max-md:p-1 max-md:scrollbar-none max-md:*:snap-start'

// the list before anything is typed; the rest is behind "Show all"
const SHOWN = 5

function SiteLink({ url, children }: { url: string; children: ReactNode }) {
  return (
    <a href={url} target="_blank" rel="noopener noreferrer" className="inline-flex w-fit items-center gap-1.5 text-sm text-econumo-link underline-offset-2 hover:underline">
      {children}
      <ExternalLink className="size-3.5" />
    </a>
  )
}

/** For who chose the service itself: one who picked a bank knows that it is supported. */
function BanksSite({ item }: { item: BankSearchItemDto }) {
  const { t } = useTranslation()
  return item.via === '' && item.banksUrl ? <SiteLink url={item.banksUrl}>{t('imports.institutions.banks_site', { name: item.name })}</SiteLink> : null
}

/** What can be connected: first what reaches many banks, always in sight, because a bank may work
    through it without being listed; then the banks, with one search over every bridge. Folded once a
    bank is connected. */
export function AvailableConnectors({ hasConnected }: { hasConnected: boolean }) {
  const { t } = useTranslation()
  const online = useOnline()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const sourcesQuery = useImportSources()
  const sources = sourcesQuery.data ?? []
  const { bridges, query: bridgeQuery, refetch: refetchBridges } = useBridges()
  const bridgesFailed = useBridgeListFailed(bridgeQuery)
  const services = useBridgeServices()
  const servicesFailed = useBridgeListFailed(services)
  const [text, setText] = useState('')
  const [all, setAll] = useState(false)
  const [unfolded, setUnfolded] = useState<boolean | null>(null)
  const search = useBankSearch(text)
  const [via, setVia] = useState<BankSearchItemDto | null>(null)
  const [asking, setAsking] = useState<BankSearchItemDto | null>(null)
  const session = useBridgeSession()
  const countriesText = useCountriesText()
  const restoring = useIsRestoring()
  const secure = window.isSecureContext

  // A connection serves the whole service, or, where the user adds banks at an intermediary, all
  // of its banks. At an intermediary without a site for the user each bank is a connection.
  const connectionsOf = (item: BankSearchItemDto) => sources.filter((s) => s.provider === item.provider
    && (item.via === '' || item.signupUrl !== '' || s.name.toLowerCase() === item.name.toLowerCase()))
  const isConnected = (provider: string) => sources.some((s) => s.provider === provider)

  const query = text.trim()
  const offered = services.data?.items ?? []
  // One connection where the user has an account serves all of its banks; elsewhere each bank is
  // one more connection.
  const hubs = offered.filter((i) => i.hub && !(i.signupUrl !== '' && isConnected(i.provider)))
  // The bridges with a page of their own have no list of banks. The built-in SimpleFIN is for
  // those who have it already, among the connected.
  const own = bridges.map(bridgeDescriptor).filter((d) => !isConnected(d.provider))
  const found = query === ''
    ? offered.filter((i) => i.via === '' && !i.hub && !isConnected(i.provider))
    : search.local.filter((i) => !hubs.some((h) => h.provider === i.provider && i.via === ''))
  const banks = query === '' ? offered.filter((i) => i.via !== '') : search.remote
  const walletName = t('imports.apple_wallet.menu_item')
  const wallet = isAppleWalletImportEnabled() && !isConnected('apple-wallet')
  const searchable = offered.length > 0 || services.data?.moreBanks === true
  // what the search does not know; a service above it finds by more than the name shown
  const above = [...(wallet ? [walletName] : []), ...own.map((d) => providerTitle(t, d))]
  const nothing = query !== '' && !search.searching && !search.failed && search.local.length + banks.length === 0 && !above.some((name) => matchRank(name, query) !== null)

  const connect = (item: BankSearchItemDto) => {
    setVia(null)
    setAsking(item)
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
          const source = queryClient.getQueryData<ImportSourceDto[]>(queryKeys.importSources)?.find((s) => s.id === sourceId)
          toast.success(t('imports.institutions.connected_toast', { name: source?.name ?? name }))
          void navigate(bankDescriptor({ id: sourceId, provider: item.provider, name }).page)
        })
      },
    })
  }
  const choose = (item: BankSearchItemDto) => {
    if (item.signupUrl || connectionsOf(item).length > 0) { // with a signup page the user needs an account there
      setVia(item)
    } else {
      connect(item)
    }
  }

  const viaName = via ? via.via || via.name : ''
  const existing = via ? connectionsOf(via) : []
  const viaText = existing.length > 0 ? (via?.via && via.signupUrl ? 'connected_text' : 'again_text') : via?.via ? 'text' : 'own_text'

  const blocked = (item: BankSearchItemDto) => !online || !secure || item.needsNewerVersion || session.running
  const serviceRow = (item: BankSearchItemDto) => (
    <li key={`${item.provider} ${item.via} ${item.name}`}>
      <button type="button" className={connectorRowClass} disabled={blocked(item)} onClick={() => choose(item)}>
        <ConnectorRowBody name={item.name} logo={item.logo} via={viaNames(item)} sub={item.needsNewerVersion ? t('imports.institutions.update_needed') : undefined} />
      </button>
    </li>
  )
  const connectors: ReactElement[] = [
    ...(wallet ? [(
      <li key="apple-wallet">
        <Link to={RouterPage.SETTINGS_APPLE_WALLET} className={connectorTileClass}><ConnectorTileBody name={walletName} icon={walletIcon} lines={[t('imports.institutions.wallet_where')]} /></Link>
      </li>
    )] : []),
    ...hubs.map((item) => (
      <li key={item.provider}>
        <button type="button" className={connectorTileClass} disabled={blocked(item)} onClick={() => choose(item)}>
          <ConnectorTileBody
            name={item.name} logo={item.logo}
            lines={[viaNames(item) ? t('imports.institutions.via', { name: viaNames(item) }) : '', item.needsNewerVersion ? t('imports.institutions.update_needed') : countriesText(item.countries)]}
          />
        </button>
      </li>
    )),
    ...own.map((d) => (
      <li key={d.provider}>
        <Link to={d.page} className={connectorTileClass}><ConnectorTileBody name={providerTitle(t, d)} /></Link>
      </li>
    )),
  ]
  const rows: ReactElement[] = [
    ...found.map(serviceRow),
    ...banks.map(serviceRow), // last: found ones arrive late and must not move a row under the finger
  ]
  // each of these goes above the next, so none is shown before the first try of all has ended
  // whether something is connected is not known before these two, and the search must not flash
  const unknown = restoring || firstTry(sourcesQuery) || firstTry(bridgeQuery)
  const loading = unknown || firstTry(services)
  // decided once: a connection made on another device must not fold what is in use here
  if (!unknown && unfolded === null) {
    setUnfolded(!hasConnected)
  }
  const open = !unknown && (unfolded === true || !hasConnected)
  const nothingLeft = query === '' && !services.data?.moreBanks && connectors.length + rows.length === 0 && sourcesQuery.isSuccess && services.isSuccess && bridgeQuery.isSuccess
  const more = query === '' && services.data?.moreBanks === true && hubs.length === 0
  const cut = query === '' && !all && rows.length > SHOWN

  const fold = () => {
    setUnfolded(!open)
    setText('')
    setAll(false)
  }

  return (
    <section aria-labelledby="connectors" className="flex flex-col gap-2">
      <div className="flex min-h-8 items-center justify-between gap-2 px-1 pt-2">
        <h2 id="connectors" className="text-xs text-muted-foreground uppercase">{t('imports.institutions.connectors')}</h2>
        {hasConnected && !unknown ? (
          <Button type="button" variant="ghost" size="sm" aria-expanded={open} aria-describedby="connectors" onClick={fold}>{t(open ? 'common.button.hide.label' : 'common.button.show.label')}</Button>
        ) : null}
      </div>
      {open ? (
        <>
          {secure || !searchable ? null : <p role="alert" className="rounded-lg bg-econumo-card px-4 py-3.5 text-sm text-muted-foreground">{t('imports.institutions.insecure')}</p>}
          {loading || connectors.length === 0 ? null : <ul className={connectors.length > IN_A_ROW ? sidewaysClass : 'grid grid-cols-3 gap-2'}>{connectors}</ul>}
          {searchable && !loading ? (
            <>
              <h3 className="px-1 pt-4 text-xs text-muted-foreground uppercase">{t('imports.institutions.find_bank')}</h3>
              <SearchInput
                value={text} onChange={(e) => setText(e.target.value)} onClear={() => setText('')} disabled={!online} maxLength={100}
                aria-label={t('imports.institutions.search_placeholder')} placeholder={t('imports.institutions.search_placeholder')} autoComplete="off" className="h-11"
              />
              {rows.length > 0 ? <ul className="flex flex-col gap-2">{cut ? rows.slice(0, SHOWN) : rows}</ul> : null}
            </>
          ) : null}
          {cut && !loading ? (
            <Button type="button" variant="secondary" className="h-11 w-full" onClick={() => setAll(true)}>{t('imports.institutions.show_all', { count: rows.length })}</Button>
          ) : null}
          {more && !loading ? <p className="px-1 text-sm text-muted-foreground">{t('imports.institutions.more_banks')}</p> : null}
          <p role="status" className="px-1 text-sm text-muted-foreground empty:hidden">
            {query !== '' && search.searching ? t('imports.institutions.searching') : nothing ? t('imports.institutions.nothing_found') : nothingLeft ? t('imports.institutions.nothing_left') : null}
          </p>
          {query !== '' && search.failed ? <p role="alert" className="px-1 text-sm text-destructive">{t('imports.institutions.search_failed')}</p> : null}
        </>
      ) : null}
      {online && (bridgesFailed || servicesFailed) ? (
        <BridgeListError
          retry={() => {
            if (bridgesFailed) refetchBridges()
            if (servicesFailed) void services.refetch()
          }}
        />
      ) : null}
      {open && !loading && hubs.length > 0 ? <p className="px-1 pt-1 text-sm text-muted-foreground">{t('imports.institutions.not_here')}</p> : null}

      <ResponsiveDialog open={via !== null} onOpenChange={(open) => !open && setVia(null)} title={via?.name ?? ''}>
        {via ? (
          <div className="flex flex-col gap-3">
            <p className="text-sm">{t(`imports.institutions.via_dialog.${viaText}`, { bank: via.name, name: viaName })}</p>
            {existing.length > 0 ? (
              <ul className="flex flex-col gap-2">
                {existing.map((s) => (
                  <li key={s.id}>
                    <Link to={bankDescriptor({ ...s, provider: via.provider }).page} className={connectorRowClass}><ConnectorRowBody name={s.name} via={viaNames(s)} /></Link>
                  </li>
                ))}
              </ul>
            ) : null}
            <BanksSite item={via} />
            {existing.length === 0 && via.signupUrl ? <SiteLink url={via.signupUrl}>{t('imports.institutions.via_dialog.signup', { name: viaName })}</SiteLink> : null}
            <div className={dialogActionsClass}>
              <Button type="button" variant="secondary" onClick={() => setVia(null)}>{t('common.button.cancel.label')}</Button>
              <Button type="button" disabled={!online} onClick={() => connect(via)}>{t(existing.length > 0 ? 'imports.institutions.via_dialog.another' : 'imports.institutions.question.continue')}</Button>
            </div>
          </div>
        ) : null}
      </ResponsiveDialog>
      {/* where the user needs an account, the dialog before this one had the link */}
      <BridgeDialog view={session.view} note={asking && !asking.signupUrl ? <BanksSite item={asking} /> : null} onClose={session.stop} />
    </section>
  )
}
