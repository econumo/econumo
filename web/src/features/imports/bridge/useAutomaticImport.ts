import { useOnline } from '@/hooks/useOnline'
import { isAppleWalletImportEnabled } from '@/lib/config'
import { useBridgeListFailed } from '../bridgeGate'
import { isBankProvider } from '../providers'
import { useImportSources } from '../queries'
import { useBridges } from '../useBridges'
import { useBridgeServices } from './useBankSearch'

/** Whether there is anything on the Automatic import page; a list that failed to load may hold something. */
export function useAutomaticImport(): boolean {
  const online = useOnline()
  const { bridges, query } = useBridges()
  const services = useBridgeServices()
  const sources = useImportSources()
  const bridgesFailed = useBridgeListFailed(query)
  const servicesFailed = useBridgeListFailed(services)
  const sourcesFailed = useBridgeListFailed(sources)
  return isAppleWalletImportEnabled()
    || bridges.length > 0
    || (services.data?.items.length ?? 0) > 0
    || (sources.data ?? []).some((s) => isBankProvider(s.provider))
    || (online && (bridgesFailed || servicesFailed || sourcesFailed))
}
