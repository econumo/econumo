import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { Query, QueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import * as notificationApi from '@/api/notification'
import type { Id } from '@/api/types'
import type { LowBalanceSettingsDto, NotificationDto, NotificationSettingsDto } from '@/api/dto/notification'
import { queryKeys } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import { toastWriteError } from '@/lib/apiError'
import { retryPolicy } from '@/lib/appQueryClient'

export const NOTIFY_DAYS_MIN = 1
export const NOTIFY_DAYS_MAX = 14
export const NOTIFY_HOUR_MIN = 5
export const NOTIFY_HOUR_MAX = 21

export function lowBalanceInRange({ days, hour }: Pick<LowBalanceSettingsDto, 'days' | 'hour'>): boolean {
  return Number.isInteger(days) && days >= NOTIFY_DAYS_MIN && days <= NOTIFY_DAYS_MAX
    && Number.isInteger(hour) && hour >= NOTIFY_HOUR_MIN && hour <= NOTIFY_HOUR_MAX
}

type SettingsQuery = Query<NotificationSettingsDto, Error, NotificationSettingsDto, readonly unknown[]>

export function useNotificationSettings(refetchInterval?: (query: SettingsQuery) => number | false) {
  return useQuery({
    queryKey: queryKeys.notificationSettings,
    queryFn: notificationApi.getNotificationSettings,
    refetchInterval,
  })
}

const updateSettingsKey = ['updateNotificationSettings'] as const

/**
 * The newest low-balance triple: a save still in flight wins over the cache,
 * whose optimistic write only lands after a tick, so two quick changes each
 * build on the one before.
 */
export function latestLowBalance(queryClient: QueryClient): LowBalanceSettingsDto | undefined {
  const pending = queryClient.getMutationCache()
    .findAll({ mutationKey: updateSettingsKey, status: 'pending' })
    .sort((a, b) => a.mutationId - b.mutationId)
    .at(-1)
  return (pending?.state.variables as LowBalanceSettingsDto | undefined)
    ?? queryClient.getQueryData<NotificationSettingsDto>(queryKeys.notificationSettings)?.lowBalance
}

/** Takes the whole low-balance triple, so overlapping saves never send a stale field. */
export function useUpdateNotificationSettings() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationKey: updateSettingsKey,
    scope: { id: 'notification-update-settings' },
    meta: { handlesOwnErrors: true },
    mutationFn: (body: LowBalanceSettingsDto) => notificationApi.updateNotificationSettings(body),
    onMutate: async (body) => {
      await queryClient.cancelQueries({ queryKey: queryKeys.notificationSettings })
      queryClient.setQueryData<NotificationSettingsDto>(queryKeys.notificationSettings, (prev) => (prev ? { ...prev, lowBalance: body } : prev))
    },
    onSuccess: (server) => {
      trackEvent(METRICS.NOTIFICATION_SETTINGS_UPDATE)
      // the rule or its window decides which warnings exist
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
      // a later save is still queued: its optimistic values must stay on screen
      // only lowBalance: a poll may have stored a newer telegram state meanwhile
      if (queryClient.isMutating({ mutationKey: updateSettingsKey }) <= 1) {
        queryClient.setQueryData<NotificationSettingsDto>(queryKeys.notificationSettings, (prev) => (prev ? { ...prev, lowBalance: server.lowBalance } : server))
      }
    },
    onError: (err) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.notificationSettings })
      toastWriteError(err)
    },
  })
}

export function useCreateTelegramLink() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: () => notificationApi.createTelegramLink(),
    // restarts the settings polling a locally expired pairing stopped
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.notificationSettings })
    },
    onError: toastWriteError,
  })
}

export function useConfirmTelegramLink() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ pairingId, code }: { pairingId: Id; code: string }) => notificationApi.confirmTelegramLink(pairingId, code),
    onSuccess: () => {
      trackEvent(METRICS.TELEGRAM_CONNECT)
    },
    // five wrong codes delete the pairing: the page must learn that too
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.notificationSettings }),
  })
}

export function useCancelTelegramLink() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: (pairingId: Id) => notificationApi.cancelTelegramLink(pairingId),
    onError: toastWriteError,
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.notificationSettings }),
  })
}

export function useDisconnectTelegram() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: () => notificationApi.disconnectTelegram(),
    onSuccess: () => {
      trackEvent(METRICS.TELEGRAM_DISCONNECT)
    },
    onError: toastWriteError,
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.notificationSettings }),
  })
}

// A 404 is an older server without the route: asking again cannot help.
function notificationListRetry(failureCount: number, error: unknown): boolean {
  return !(isAxiosError(error) && error.response?.status === 404) && retryPolicy(failureCount, error)
}

export function useNotificationList() {
  return useQuery({
    queryKey: queryKeys.notifications,
    queryFn: notificationApi.getNotificationList,
    refetchOnWindowFocus: true,
    // paused while the app is in the background (refetchIntervalInBackground is off)
    refetchInterval: 60_000,
    retry: notificationListRetry,
  })
}

export function useDismissNotification() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: (id: Id) => notificationApi.dismissNotification(id),
    onSuccess: (_res, id) => {
      trackEvent(METRICS.NOTIFICATION_DISMISS)
      queryClient.setQueryData<NotificationDto[]>(queryKeys.notifications, (prev) => prev?.filter((n) => n.id !== id))
    },
    onError: toastWriteError,
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.notifications }),
  })
}
