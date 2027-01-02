import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import type { ImportCardDto, ImportSourceDto } from '@/api/dto/imports'
import { RouterPage } from '@/app/router-pages'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { isSyncProblem } from '@/features/inbox/useInbox'
import { apiErrorMessage } from '@/lib/apiError'
import { formatDateTime, parseDateTime, parseUtcDateTime } from '@/lib/datetime'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { useBridgeListFailed } from '../bridgeGate'
import { ErrorRow } from '../BridgeListStatus'
import { isBankProvider, isEBridgeProvider, sourceDescriptor, sourceDisplayName, viaNames } from '../providers'
import { useImportSources } from '../queries'
import { useBridges } from '../useBridges'
import { useImportKey } from '../useImportKey'
import { AvailableConnectors } from './AvailableConnectors'
import { connectorRowClass, ConnectorRowBody, walletIcon } from './ConnectorRow'
import { useBridgeServices } from './useBankSearch'

export function InstitutionsPage() {
  const { t } = useTranslation()
  const sourcesQuery = useImportSources()
  const wallet = sourcesQuery.data?.find((s) => s.provider === 'apple-wallet')
  const sources = (sourcesQuery.data ?? []).filter((s) => isBankProvider(s.provider))
  const { state: key } = useImportKey()
  const { bridges, query: bridgeQuery } = useBridges()
  const bridgesFailed = useBridgeListFailed(bridgeQuery)
  const services = useBridgeServices()
  const unavailableOffline = useUnavailableOffline(sourcesQuery)

  const logos = new Map((services.data?.items ?? []).filter((i) => i.via === '').map((i) => [i.provider as string, i.logo]))
  const connected = sources.flatMap((source) => {
    const descriptor = sourceDescriptor(source, bridges)
    return descriptor ? [{ source, page: descriptor.page, name: sourceDisplayName(t, source, descriptor) }] : []
  })

  // a source may only seem to have no page until the list of bridges is here
  const empty = sourcesQuery.data !== undefined && !wallet && connected.length === 0 && (sources.length === 0 || (bridgeQuery.isSuccess && !bridgesFailed))

  // the first thing there is to do; the times only when there is nothing
  const status = (source: ImportSourceDto): { sub: string; tone?: string } => {
    if (isEBridgeProvider(source.provider) && !source.connected) {
      return { sub: t('imports.institutions.sign_in'), tone: 'text-econumo-link' }
    }
    if (isEBridgeProvider(source.provider) && key.status === 'locked') {
      return { sub: t('imports.institutions.passphrase.enter'), tone: 'text-econumo-link' }
    }
    if (isSyncProblem(source)) {
      return { sub: t('imports.institutions.sync_problem'), tone: 'text-destructive' }
    }
    if (source.cards.every((c) => c.state !== 'mapped')) {
      return { sub: t('imports.institutions.choose_accounts'), tone: 'text-econumo-link' }
    }
    return { sub: source.lastSyncedAt ? t('imports.simplefin.sync.last_synced', { date: formatDateTime(parseUtcDateTime(source.lastSyncedAt)) }) : t('imports.simplefin.sync.never') }
  }

  const walletStatus = (cards: ImportCardDto[]): { sub: string; tone?: string } => {
    if (cards.some((c) => c.state === 'unmapped')) {
      return { sub: t('imports.apple_wallet.cards.needs_mapping'), tone: 'text-econumo-link' }
    }
    // the phone's own clock, not UTC
    const last = cards.map((c) => c.lastSeenAt).sort().at(-1)
    return { sub: last ? t('imports.institutions.wallet_last', { date: formatDateTime(parseDateTime(last)) }) : t('imports.institutions.wallet_none') }
  }

  return (
    <SettingsShell title={t('imports.institutions.title')} backTo={RouterPage.SETTINGS}>
      <div className="mx-auto flex w-full max-w-xl flex-col gap-4">
        {unavailableOffline ? <OfflineUnavailable compact /> : null}
        {sourcesQuery.isError && !unavailableOffline ? <ErrorRow message={apiErrorMessage(sourcesQuery.error)} retry={() => void sourcesQuery.refetch()} /> : null}
        {empty ? <p className="px-1 text-sm text-muted-foreground">{t('imports.institutions.intro')}</p> : null}
        {wallet || connected.length > 0 ? (
          <section aria-labelledby="connected" className="flex flex-col gap-2">
            <h2 id="connected" className="px-1 pt-2 text-xs text-muted-foreground uppercase">{t('imports.institutions.connected')}</h2>
            <ul className="flex flex-col gap-2">
              {wallet ? (
                <li>
                  <Link to={RouterPage.SETTINGS_APPLE_WALLET} className={connectorRowClass}>
                    <ConnectorRowBody name={t('imports.apple_wallet.menu_item')} icon={walletIcon} where={t('imports.institutions.wallet_where')} {...walletStatus(wallet.cards)} />
                  </Link>
                </li>
              ) : null}
              {connected.map(({ source, page, name }) => (
                <li key={source.id}>
                  <Link to={page} className={connectorRowClass}>
                    <ConnectorRowBody name={name} logo={logos.get(source.provider)} via={viaNames(source)} {...status(source)} />
                  </Link>
                </li>
              ))}
            </ul>
          </section>
        ) : null}
        <AvailableConnectors hasConnected={connected.length > 0} />
      </div>
    </SettingsShell>
  )
}
