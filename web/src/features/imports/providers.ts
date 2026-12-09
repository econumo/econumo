import type { BridgeProvider, ImportBridgeDto, ImportProvider, PullProvider } from '@/api/dto/imports'
import { RouterPage } from '@/app/router-pages'
import { isSimpleFINImportEnabled } from '@/lib/config'
import { SIMPLEFIN_BRIDGE_URL } from './simplefinBridge'

const BRIDGE_PREFIX = 'bridge:'

export function isPullProvider(p: ImportProvider | undefined): p is PullProvider {
  return p !== undefined && p !== 'apple-wallet'
}

export function isBridgeProvider(p: ImportProvider | undefined): p is BridgeProvider {
  return p !== undefined && p.startsWith(BRIDGE_PREFIX)
}

export function bridgeId(p: BridgeProvider): string {
  return p.slice(BRIDGE_PREFIX.length)
}

// An operator names a bridge, and that name must never reach analytics.
export function analyticsProvider(p: ImportProvider): 'apple-wallet' | 'simplefin' | 'bridge' {
  return isBridgeProvider(p) ? 'bridge' : p
}

export interface PullProviderDescriptor {
  provider: PullProvider
  name: string
  page: string
  history: string
  run: (id: string) => string
  site?: string
}

export const simplefinDescriptor: PullProviderDescriptor = {
  provider: 'simplefin',
  name: 'SimpleFIN',
  page: RouterPage.SETTINGS_SIMPLEFIN,
  history: RouterPage.SETTINGS_SIMPLEFIN_HISTORY,
  run: (id) => RouterPage.SETTINGS_SIMPLEFIN_RUN.replace(':id', id),
  site: SIMPLEFIN_BRIDGE_URL,
}

export function bridgeDescriptor(bridge: ImportBridgeDto): PullProviderDescriptor {
  const id = bridgeId(bridge.provider)
  return {
    provider: bridge.provider,
    name: bridge.name,
    page: RouterPage.SETTINGS_BRIDGE.replace(':bridge', id),
    history: RouterPage.SETTINGS_BRIDGE_HISTORY.replace(':bridge', id),
    run: (runId) => RouterPage.SETTINGS_BRIDGE_RUN.replace(':bridge', id).replace(':id', runId),
  }
}

export function descriptorFor(provider: ImportProvider, bridges: ImportBridgeDto[]): PullProviderDescriptor | null {
  if (provider === 'simplefin') {
    return isSimpleFINImportEnabled() ? simplefinDescriptor : null
  }
  if (!isBridgeProvider(provider)) {
    return null
  }
  const bridge = bridges.find((b) => b.provider === provider)
  return bridge ? bridgeDescriptor(bridge) : null
}

// A bridge goes by the name its operator gives it now; a SimpleFIN source keeps the one it was
// stored with.
export function sourceDisplayName(source: { provider: ImportProvider; name: string }, descriptor: PullProviderDescriptor | null): string {
  return descriptor && isBridgeProvider(source.provider) ? descriptor.name : source.name
}
