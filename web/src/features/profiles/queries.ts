import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import * as desktopApi from '@/api/desktop'
import { queryKeys } from '@/app/queryKeys'
import { authNetworkMode, startSession } from '@/features/auth/queries'
import { takePostLoginRedirect } from '@/features/authserver/postLoginRedirect'
import { METRICS, trackEvent } from '@/lib/metrics'

// startSession clears the cache, which would rebuild the list as pending and
// refetch it before the page has left: a signed-in client stops reading it.
const signedIn = new WeakSet<QueryClient>()

async function signIn(queryClient: QueryClient, data: Parameters<typeof startSession>[1]) {
  signedIn.add(queryClient)
  await startSession(queryClient, data)
}

export function useProfileList() {
  const queryClient = useQueryClient()
  return useQuery({
    enabled: !signedIn.has(queryClient),
    queryKey: queryKeys.desktopProfiles,
    queryFn: desktopApi.getProfileList,
    networkMode: authNetworkMode,
    retry: false,
  })
}

export function useOpenProfile() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    networkMode: authNetworkMode,
    mutationFn: (input: { id: string; password?: string }) => desktopApi.openProfile(input),
    onSuccess: async (data) => {
      await signIn(queryClient, data)
      trackEvent(METRICS.PROFILE_OPEN)
      // Right after startSession cleared the cache, before React can re-render the
      // list as pending and refetch it.
      window.location.assign(takePostLoginRedirect())
    },
  })
}

export function useCreateProfile() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    networkMode: authNetworkMode,
    mutationFn: (input: { name: string; email: string; password?: string }) => desktopApi.createProfile(input),
    onSuccess: async (data) => {
      await signIn(queryClient, data)
      trackEvent(METRICS.PROFILE_CREATE)
      window.location.assign(takePostLoginRedirect())
    },
  })
}

export function useSetPassword() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: (password: string) => desktopApi.setPassword({ password }),
    onSuccess: async () => {
      trackEvent(METRICS.PASSWORD_SET)
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.user }),
        queryClient.invalidateQueries({ queryKey: queryKeys.desktopProfiles }),
      ])
    },
  })
}

export function useRemovePassword() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: (password: string) => desktopApi.removePassword({ password }),
    onSuccess: async () => {
      trackEvent(METRICS.PASSWORD_REMOVE)
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.user }),
        queryClient.invalidateQueries({ queryKey: queryKeys.desktopProfiles }),
      ])
    },
  })
}
