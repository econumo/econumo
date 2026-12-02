import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import * as desktopApi from '@/api/desktop'
import { queryKeys } from '@/app/queryKeys'
import { authNetworkMode, startSession } from '@/features/auth/queries'
import { METRICS, trackEvent } from '@/lib/metrics'
import { activeConfig, clearConfig } from '@/features/appLock/config'
import { unlock } from '@/features/appLock/lockStore'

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
    // The password is how a forgotten PIN is reset on this computer, so the
    // profile's app lock goes with it, before anything re-renders as passwordless.
    mutationFn: async (password: string) => {
      await desktopApi.removePassword({ password })
      const lockCleared = activeConfig() !== null
      if (lockCleared) {
        clearConfig()
        unlock()
      }
      return { lockCleared }
    },
    onSuccess: async () => {
      trackEvent(METRICS.PASSWORD_REMOVE)
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.user }),
        queryClient.invalidateQueries({ queryKey: queryKeys.desktopProfiles }),
      ])
    },
  })
}
