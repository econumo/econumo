import { useEffect, useMemo, useRef } from 'react'
import type { FetchStatus } from '@tanstack/react-query'
import type { BridgeProvider } from '@/api/dto/imports'
import { useOnline } from '@/hooks/useOnline'
import { bridgeDescriptor, type PullProviderDescriptor } from './providers'
import { useBridges } from './useBridges'

// A read cancelled because the app moved to another server ends idle with nothing and no
// error; nothing loads it again by itself, so it is offered for retry like a failure.
export function bridgeListFailed(query: { data?: unknown; fetchStatus: FetchStatus; isError: boolean }): boolean {
  return query.isError || (query.data === undefined && query.fetchStatus === 'idle')
}

export type BridgeGate =
  | { kind: 'ready'; descriptor: PullProviderDescriptor; failed: boolean }
  | { kind: 'loading' }
  | { kind: 'offline' }
  | { kind: 'failed' }
  | { kind: 'gone' }

// A bridge counts as removed only when this mount's own read answered without it: a list
// restored from an earlier visit, or cached within its stale time, may predate a removal or
// a rename, and a failed read says nothing either way.
export function useBridgeGate(provider: BridgeProvider): { gate: BridgeGate; error: unknown; retry: () => void } {
  const online = useOnline()
  const { bridges, confirmed, query, refetch } = useBridges()
  const bridge = bridges.find((b) => b.provider === provider)
  const name = bridge?.name
  const descriptor = useMemo(() => (name === undefined ? null : bridgeDescriptor({ provider, name })), [provider, name])
  const failed = bridgeListFailed(query)

  // one refresh per page, joined to a read already running and never repeated after a failure
  const asked = useRef<string | null>(null)
  const { refetch: refetchQuery } = query
  useEffect(() => {
    if (confirmed || asked.current === provider) {
      return
    }
    asked.current = provider
    void refetchQuery({ cancelRefetch: false })
  }, [confirmed, provider, refetchQuery])

  let gate: BridgeGate
  if (descriptor) {
    gate = { kind: 'ready', descriptor, failed: online && failed }
  } else if ((!online || query.fetchStatus === 'paused') && !confirmed) {
    gate = { kind: 'offline' }
  } else if (failed) {
    gate = { kind: 'failed' }
  } else if (confirmed) {
    gate = { kind: 'gone' }
  } else {
    gate = { kind: 'loading' }
  }
  return { gate, error: query.error, retry: refetch }
}
