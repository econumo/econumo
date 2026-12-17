import axios from 'axios'
import { MutationCache, QueryClient, onlineManager } from '@tanstack/react-query'
import { toast } from 'sonner'
import { queryKeys } from '@/app/queryKeys'
import { installConnectivity } from '@/features/apps/connectivity'
import { installAnswerWatch } from '@/features/apps/listAnswer'
import { apiErrorMessage } from './apiError'
import { isDesktop } from './config'

declare module '@tanstack/react-query' {
  interface Register {
    // skipInvalidate: a read that travels as a POST changes nothing.
    mutationMeta: { handlesOwnErrors?: boolean; skipInvalidate?: boolean }
  }
}

/** For a mutation hook whose callers differ: the ones that show the failure themselves pass this. */
export type OwnErrorHandling = { handlesOwnErrors?: boolean }

// A leaf module on purpose: queryPersist imports the transaction sync, which
// reaches the api client and through it the app's queryClient singleton, so
// the singleton's factory must not live behind that cycle.
export const CACHE_MAX_AGE_MS = 24 * 60 * 60 * 1000

// An unreachable backend (network error — no HTTP response) retries forever
// with capped backoff, so the boot loader recovers by itself once the backend
// is back. HTTP errors keep the default three attempts.
export function retryPolicy(failureCount: number, error: unknown): boolean {
  if (axios.isAxiosError(error) && !error.response) {
    return true
  }
  return failureCount < 3
}

// Reports aggregate every write the app can make (transactions, imports,
// classification merges, recurring posts, plans, account deletes), and those
// writes invalidate their own queries from a dozen places. Every one of them
// is a mutation, so a successful mutation of any kind marks the reports stale;
// an inactive report only refetches when it is next shown.
export function invalidateReports(client: QueryClient): void {
  void client.invalidateQueries({ queryKey: queryKeys.reportFlow })
  void client.invalidateQueries({ queryKey: queryKeys.reportNetWorth })
}

// Everything any write may have changed without saying so: the reports, and
// the import suggestions (editing a suggested transaction or making a rule can clear one).
export function invalidateAfterWrite(client: QueryClient): void {
  invalidateReports(client)
  void client.invalidateQueries({ queryKey: queryKeys.importSuggestions })
}

export function createAppQueryClient() {
  // The manager assumes online until the first browser event, so an app opened
  // with no network would retry every read forever.
  if (isDesktop()) {
    // The server is a local process: a browser offline event says nothing about it.
    onlineManager.setOnline(true)
    onlineManager.setEventListener(() => () => {})
  } else {
    onlineManager.setOnline(navigator.onLine !== false)
  }
  const client: QueryClient = new QueryClient({
    mutationCache: new MutationCache({
      onSuccess: (_data, _variables, _context, mutation) => {
        if (!mutation.meta?.skipInvalidate) invalidateAfterWrite(client)
      },
      // With networkMode 'always' an offline write fails at once, and a site
      // with no error handling of its own would otherwise fail silently. A
      // `mutate(v, { onError })` or a try around `mutateAsync` is invisible here,
      // so such a hook says so through its meta.
      onError: (error, _variables, _result, mutation) => {
        if (axios.isAxiosError(error) && !error.response && !mutation.options.onError && !mutation.meta?.handlesOwnErrors) {
          toast.error(apiErrorMessage(error), { id: 'no-response' })
        }
      },
    }),
    defaultOptions: {
      // gcTime must outlive the persister's maxAge, or queries get
      // garbage-collected out of the persisted snapshot before it expires.
      queries: { gcTime: CACHE_MAX_AGE_MS, retry: retryPolicy },
      // A write outside the queue fails at once offline rather than pausing with its form open.
      mutations: { networkMode: 'always', retry: false },
    },
  })
  // At creation, so an answer fetched with no observer mounted (probeAppList, in appListQuery) is watched too.
  installAnswerWatch(client)
  installConnectivity(client)
  return client
}
