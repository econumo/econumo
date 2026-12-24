import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import type { ImportSourceDto } from '@/api/dto/imports'
import { RouterPage } from '@/app/router-pages'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { isSyncProblem } from '@/features/inbox/useInbox'
import { apiErrorMessage } from '@/lib/apiError'
import { formatDateTime, parseDateTime } from '@/lib/datetime'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { useBridgeListFailed } from '../bridgeGate'
import { ErrorRow } from '../BridgeListStatus'
import { isBankProvider, isEBridgeProvider, sourceDescriptor, sourceDisplayName } from '../providers'
import { useImportSources } from '../queries'
import { useBridges } from '../useBridges'
import { AvailableConnectors } from './AvailableConnectors'
import { connectionStore } from './connectionStore'
import { connectorRowClass, ConnectorRowBody } from './ConnectorRow'
import { useBridgeServices } from './useBankSearch'

/** The connection ids signed in on this device by source, null until read. */
function useSignedIn(sources: ImportSourceDto[] | undefined): Map<string, string> | null {
  const [signedIn, setSignedIn] = useState<Map<string, string> | null>(null)
  useEffect(() => {
    let mounted = true
    connectionStore.signedIn().catch(() => new Map<string, string>()).then((found) => {
      if (mounted) {
        setSignedIn(found)
      }
    })
    return () => {
      mounted = false
    }
    // a sync in the background may have dropped a sign-in, and always changes the list
  }, [sources])
  return signedIn
}

export function InstitutionsPage() {
  const { t } = useTranslation()
  const sourcesQuery = useImportSources()
  const sources = (sourcesQuery.data ?? []).filter((s) => isBankProvider(s.provider))
  const signedIn = useSignedIn(sourcesQuery.data)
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
  const empty = sourcesQuery.data !== undefined && connected.length === 0 && (sources.length === 0 || (bridgeQuery.isSuccess && !bridgesFailed))

  // the first thing there is to do; the times only when there is nothing
  const status = (source: ImportSourceDto): { sub: string; tone?: string } => {
    if (isEBridgeProvider(source.provider) && signedIn && signedIn.get(source.id) !== source.connectionId) {
      return { sub: t('imports.institutions.device_button'), tone: 'text-econumo-link' }
    }
    if (isSyncProblem(source)) {
      return { sub: t('imports.institutions.sync_problem'), tone: 'text-destructive' }
    }
    if (source.cards.every((c) => c.state === 'unmapped')) {
      return { sub: t('imports.institutions.choose_accounts'), tone: 'text-econumo-link' }
    }
    return { sub: source.lastSyncedAt ? t('imports.simplefin.sync.last_synced', { date: formatDateTime(parseDateTime(source.lastSyncedAt)) }) : t('imports.simplefin.sync.never') }
  }

  return (
    <SettingsShell title={t('imports.institutions.title')} backTo={RouterPage.SETTINGS}>
      <div className="mx-auto flex w-full max-w-xl flex-col gap-4">
        {unavailableOffline ? <OfflineUnavailable compact /> : null}
        {sourcesQuery.isError && !unavailableOffline ? <ErrorRow message={apiErrorMessage(sourcesQuery.error)} retry={() => void sourcesQuery.refetch()} /> : null}
        {empty ? <p className="px-1 text-sm text-muted-foreground">{t('imports.institutions.intro')}</p> : null}
        {connected.length > 0 ? (
          <section aria-labelledby="connected" className="flex flex-col gap-2">
            <h2 id="connected" className="px-1 pt-2 text-xs text-muted-foreground uppercase">{t('imports.institutions.connected')}</h2>
            <ul className="flex flex-col gap-2">
              {connected.map(({ source, page, name }) => (
                <li key={source.id}>
                  <Link to={page} className={connectorRowClass}>
                    <ConnectorRowBody name={name} logo={logos.get(source.provider)} {...status(source)} />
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
