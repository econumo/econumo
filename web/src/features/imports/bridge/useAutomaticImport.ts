import { useOnline } from '@/hooks/useOnline'
import { isSimpleFINImportEnabled } from '@/lib/config'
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
  const { data: sources = [] } = useImportSources()
  const bridgesFailed = useBridgeListFailed(query)
  const servicesFailed = useBridgeListFailed(services)
  return isSimpleFINImportEnabled()
    || bridges.length > 0
    || (services.data?.items.length ?? 0) > 0
    || sources.some((s) => isBankProvider(s.provider))
    || (online && (bridgesFailed || servicesFailed))
}
