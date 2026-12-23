import { useMutation, useQueryClient, type QueryClient } from '@tanstack/react-query'
import * as userApi from '@/api/user'
import type { UserLoginItemDto } from '@/api/dto/user'
import { refreshAuthMethodFlags } from '@/api/oauth'
import { endAppsSession } from '@/features/apps/session'
import { endAuditSession } from '@/features/audit/session'
import { forgetOtherUsersBankConnections } from '@/features/imports/bridge/forget'
import { clearPersistedQueryCache } from '@/lib/queryPersist'
import { primeSessionAnalytics } from '@/lib/sessionAnalytics'
import { setToken } from '@/lib/storage'
import { METRICS, trackEvent } from '@/lib/metrics'

// Signing in must fail where the user can see it: paused, the form would stay
// locked until the network returned and then send whatever was typed first.
export const authNetworkMode = 'always'

// The one place a fresh {token, user} becomes the session: password login and
// the desktop profile screen.
export async function startSession(queryClient: QueryClient, session: UserLoginItemDto): Promise<void> {
  // Before the caller's sign-in event, which would otherwise go out with no
  // identity, or not at all under the previous user's opt-out.
  primeSessionAnalytics(session.user)
  // The new session may belong to a different user: neither the persisted
  // finances nor the ones still in memory (no reload since a 401 sent the
  // previous user here) may reach them. Same order as the oauth exchange.
  await queryClient.cancelQueries()
  endAppsSession(queryClient)
  endAuditSession(queryClient)
  await clearPersistedQueryCache()
  await forgetOtherUsersBankConnections(session.user.id)
  queryClient.clear()
  setToken(session.token, session.user.id)
  // After the token is stored, never before: the probe is fired without
  // awaiting, so an unauthenticated 401 would reach the response
  // interceptor and be read as an expired session.
  refreshAuthMethodFlags()
}

export function useLogin() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    networkMode: authNetworkMode,
    mutationFn: ({ username, password }: { username: string; password: string }) => userApi.login(username, password),
    onSuccess: async (data) => {
      await startSession(queryClient, data)
      trackEvent(METRICS.USER_LOGIN)
    },
  })
}

export function useConfirmEmail() {
  return useMutation({
    meta: { handlesOwnErrors: true },
    networkMode: authNetworkMode,
    mutationFn: ({ username, code }: { username: string; code: string }) => userApi.confirmEmail(username, code),
    onSuccess: () => trackEvent(METRICS.EMAIL_VERIFICATION_COMPLETED),
  })
}

export function useResendVerification() {
  return useMutation({
    meta: { handlesOwnErrors: true },
    networkMode: authNetworkMode,
    mutationFn: ({ username }: { username: string }) => userApi.resendVerificationCode(username),
    onSuccess: () => trackEvent(METRICS.EMAIL_VERIFICATION_RESENT),
  })
}

export function useRegister() {
  return useMutation({
    meta: { handlesOwnErrors: true },
    networkMode: authNetworkMode,
    mutationFn: ({ email, password, name }: { email: string; password: string; name: string }) =>
      userApi.register(email, password, name),
    onSuccess: () => trackEvent(METRICS.USER_REGISTRATION),
  })
}

export function useRemindPassword() {
  return useMutation({
    meta: { handlesOwnErrors: true },
    networkMode: authNetworkMode,
    mutationFn: ({ username }: { username: string }) => userApi.remindPassword(username),
    onSuccess: () => trackEvent(METRICS.USER_REMIND_PASSWORD),
  })
}

export function useResetPassword() {
  return useMutation({
    meta: { handlesOwnErrors: true },
    networkMode: authNetworkMode,
    mutationFn: ({ username, code, password }: { username: string; code: string; password: string }) =>
      userApi.resetPassword(username, code, password),
    onSuccess: () => trackEvent(METRICS.USER_RESET_PASSWORD),
  })
}
