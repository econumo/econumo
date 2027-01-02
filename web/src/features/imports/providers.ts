import type { TFunction } from 'i18next'
import type { Id } from '@/api/types'
import type { BridgeProvider, EBridgeProvider, ImportBridgeDto, ImportProvider, PullProvider } from '@/api/dto/imports'
import { RouterPage } from '@/app/router-pages'
import { isSimpleFINImportEnabled } from '@/lib/config'
import { SIMPLEFIN_BRIDGE_URL } from './simplefinBridge'

const BRIDGE_PREFIX = 'bridge:'
const EBRIDGE_PREFIX = 'ebridge:'

export function isPullProvider(p: ImportProvider | undefined): p is PullProvider {
  return p === 'simplefin' || isBridgeProvider(p)
}

export function isBridgeProvider(p: ImportProvider | undefined): p is BridgeProvider {
  return p !== undefined && p.startsWith(BRIDGE_PREFIX)
}

/** everything that syncs with a bank; Apple Wallet is pushed to and never does */
export function isBankProvider(p: ImportProvider | undefined): p is PullProvider | EBridgeProvider {
  return p !== undefined && p !== 'apple-wallet'
}

/** a bank connected through docs/econumo-bridges.md */
export function isEBridgeProvider(p: ImportProvider | undefined): p is EBridgeProvider {
  return p !== undefined && p.startsWith(EBRIDGE_PREFIX)
}

export function bridgeId(p: BridgeProvider): string {
  return p.slice(BRIDGE_PREFIX.length)
}

// An operator names a bridge, and that name must never reach analytics.
export function analyticsProvider(p: ImportProvider): 'apple-wallet' | 'simplefin' | 'bridge' {
  return isBridgeProvider(p) || isEBridgeProvider(p) ? 'bridge' : p
}

export interface SourceDescriptor {
  provider: PullProvider | EBridgeProvider
  /** set where a provider may have several sources */
  sourceId?: Id
  name: string
  page: string
  history: string
  run: (id: string) => string
  site?: string
}

export interface PullProviderDescriptor extends SourceDescriptor {
  provider: PullProvider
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

/** What stands between the user and the bank: the intermediary, then the bridge, unless it has the same name. */
export function viaNames({ name, via, bridge }: { name: string; via?: string; bridge?: string }): string {
  const seen = new Set([name.toLowerCase()])
  return [via, bridge].filter((n): n is string => {
    const key = n?.toLowerCase()
    return !!key && !seen.has(key) && !!seen.add(key)
  }).join(', ')
}

interface NamedSource {
  id: Id
  provider: ImportProvider
  name: string
}

/** The page of one connection: a user may have several at one service. */
export function bankDescriptor({ id: sourceId, provider, name }: NamedSource & { provider: EBridgeProvider }): SourceDescriptor {
  const path = (route: string) => route.replace(':source', sourceId)
  return {
    provider,
    sourceId,
    name,
    page: path(RouterPage.SETTINGS_INSTITUTION),
    history: path(RouterPage.SETTINGS_INSTITUTION_HISTORY),
    run: (runId) => path(RouterPage.SETTINGS_INSTITUTION_RUN).replace(':id', runId),
  }
}

export function sourceDescriptor(source: NamedSource, bridges: ImportBridgeDto[]): SourceDescriptor | null {
  const { provider } = source
  return isEBridgeProvider(provider) ? bankDescriptor({ ...source, provider }) : descriptorFor(provider, bridges)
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
export function sourceDisplayName(t: TFunction, source: { provider: ImportProvider; name: string }, descriptor: SourceDescriptor | null): string {
  return providerTitle(t, { provider: source.provider, name: descriptor && isBridgeProvider(source.provider) ? descriptor.name : source.name })
}

// A bridge may offer SimpleFIN too, and both are listed on one page.
export function providerTitle(t: TFunction, { provider, name }: { provider: ImportProvider; name: string }): string {
  return provider === 'simplefin' ? t('imports.simplefin.legacy', { name }) : name
}

export function institutionCrumbs(t: TFunction): { label: string; to: string }[] {
  return [
    { label: t('settings.page.header_desktop'), to: RouterPage.SETTINGS },
    { label: t('imports.institutions.title'), to: RouterPage.SETTINGS_INSTITUTIONS },
  ]
}
