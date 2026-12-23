import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import * as authserverApi from '@/api/authserver'
import type { ApproveAuthorizationDto, AuthorizationRequestDto } from '@/api/dto/authserver'
import type { Id } from '@/api/types'
import { queryKeys } from '@/app/queryKeys'
import { applyRemoval, mutationContext } from '@/features/apps/authority'
import { bounded, boundedInvalidate, requestAppsRefetch } from '@/features/apps/connectivity'
import { currentSession, isSameSession } from '@/features/apps/session'
import { METRICS, trackEvent } from '@/lib/metrics'
import { clearPostLoginRedirect } from './postLoginRedirect'

export class InvalidRedirectError extends Error {}

// The redirect comes from the server's own checks, but it ends up in
// location.assign, so a javascript:/data: URL must never get there.
export function isSafeRedirectUrl(url: string): boolean {
  try {
    const { protocol } = new URL(url)
    return protocol === 'https:' || protocol === 'http:'
  } catch {
    return false
  }
}

async function safeDecision(decision: Promise<{ redirectUrl: string }>) {
  const result = await decision
  if (!isSafeRedirectUrl(result.redirectUrl)) {
    throw new InvalidRedirectError()
  }
  return result
}

export function useAuthorizationRequest(req: AuthorizationRequestDto) {
  return useQuery({
    queryKey: ['authserver', 'authorization-request', req],
    queryFn: () => authserverApi.getAuthorizationRequest(req),
    retry: false,
    refetchOnWindowFocus: false,
  })
}

export function useApproveAuthorization() {
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: (req: ApproveAuthorizationDto) => safeDecision(authserverApi.approveAuthorization(req)),
    onSuccess: ({ redirectUrl }) => {
      trackEvent(METRICS.CONNECTED_APP_APPROVE, {})
      clearPostLoginRedirect()
      window.location.assign(redirectUrl)
    },
  })
}

export function useDeclineAuthorization() {
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: (req: AuthorizationRequestDto) => safeDecision(authserverApi.declineAuthorization(req)),
    onSuccess: ({ redirectUrl }) => {
      clearPostLoginRedirect()
      window.location.assign(redirectUrl)
    },
  })
}

// Under the 'authserver' root so queryPersist keeps it out of the stored cache
// along with the rest of this feature.
export const connectedAppsKey = ['authserver', 'connected-apps'] as const

export function useConnectedApps() {
  return useQuery({ queryKey: connectedAppsKey, queryFn: authserverApi.getConnectedApps })
}

export function useRevokeConnectedApp() {
  const queryClient = useQueryClient()
  return useMutation({
    // The id is a client's, not an app's: every key is snapshot, and the answer names the app.
    mutationFn: async (id: Id) => {
      const ctx = mutationContext('all')
      const removed = await authserverApi.revokeConnectedApp(id)
      if (ctx !== null) {
        applyRemoval(queryClient, removed, null, ctx)
      }
      return removed
    },
    onMutate: currentSession,
    onSuccess: (_data, _id, started) => {
      trackEvent(METRICS.CONNECTED_APP_REVOKE, {})
      // an embedded app's grant carries its approval, its notices and its dot
      const appLists = isSameSession(started)
        ? [bounded(requestAppsRefetch(queryClient)), boundedInvalidate(queryClient, { queryKey: queryKeys.appNotifications })]
        : []
      return Promise.all([boundedInvalidate(queryClient, { queryKey: connectedAppsKey }), ...appLists])
    },
  })
}
