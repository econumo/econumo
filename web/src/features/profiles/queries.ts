import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import * as desktopApi from '@/api/desktop'
import { queryKeys } from '@/app/queryKeys'
import { authNetworkMode, startSession } from '@/features/auth/queries'
import { METRICS, trackEvent } from '@/lib/metrics'

export function useProfileList() {
  return useQuery({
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
    onSuccess: async (data, input) => {
      // Opening a passwordless profile proves nothing, so that profile's own
      // app lock still asks for its PIN.
      await startSession(queryClient, data, { proven: input.password !== undefined })
      trackEvent(METRICS.PROFILE_OPEN)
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
      await startSession(queryClient, data)
      trackEvent(METRICS.PROFILE_CREATE)
    },
  })
}
