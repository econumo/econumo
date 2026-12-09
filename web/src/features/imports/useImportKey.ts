import { useQuery, useQueryClient } from '@tanstack/react-query'
import type { ImportCredentialKeyDto } from '@/api/dto/imports'
import { queryKeys } from '@/app/queryKeys'
import { loadStoredKey } from '@/lib/importCrypto'
import { useImportCredentialKey } from './queries'

export type ImportKeyState =
  | { status: 'loading' }
  | { status: 'none' }
  // stale: this device holds a key, but not the one the server's wrapped
  // form describes — the passphrase was reset on another device.
  | { status: 'locked'; wrapped: ImportCredentialKeyDto; stale: boolean }
  | { status: 'unlocked'; wrapped: ImportCredentialKeyDto }
  // the key request failed and no key is cached: never read as "no key", which would offer a
  // new passphrase and replace a key the server holds. A cached "no key" counts as nothing:
  // another device may have set one since.
  | { status: 'error' }

// Server half: the passphrase-wrapped key (shared by every device). Local
// half: whether THIS device holds the unwrapped key in IndexedDB. Both are
// queries so a successful unlock/forget only has to invalidate the local one.
// remote is exposed so a page can tell, offline, a server key never loaded on
// this device (it waits for the network) from the local IndexedDB read, which
// is pending for a moment on every mount.
export function useImportKey(): {
  state: ImportKeyState
  refresh: () => void
  retry: () => void
  remote: ReturnType<typeof useImportCredentialKey>
} {
  const queryClient = useQueryClient()
  const remote = useImportCredentialKey()
  const local = useQuery({ queryKey: queryKeys.importLocalKey, queryFn: loadStoredKey, staleTime: Infinity, gcTime: 0, networkMode: 'always' })
  const refresh = () => void queryClient.invalidateQueries({ queryKey: queryKeys.importLocalKey })
  const retry = () => void remote.refetch()
  const result = (state: ImportKeyState) => ({ state, refresh, retry, remote })
  if (remote.isError && !remote.data) {
    return result({ status: 'error' })
  }
  if (remote.isPending || local.isPending) {
    return result({ status: 'loading' })
  }
  if (!remote.data) {
    return result({ status: 'none' })
  }
  if (local.data?.tag === remote.data.wrappedDataKey) {
    return result({ status: 'unlocked', wrapped: remote.data })
  }
  return result({ status: 'locked', wrapped: remote.data, stale: local.data !== null })
}
