import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { Query, QueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import * as notificationApi from '@/api/notification'
import type { Id } from '@/api/types'
import type { NotificationDto, NotificationSettingsDto, UpdateNotificationSettingsDto } from '@/api/dto/notification'
import { queryKeys } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import { toastWriteError } from '@/lib/apiError'
import { retryPolicy } from '@/lib/appQueryClient'

export const NOTIFY_FROM_MIN = 5
export const NOTIFY_FROM_MAX = 22
export const NOTIFY_TO_MIN = 6
export const NOTIFY_TO_MAX = 23

export function rangeValid({ from, to }: Pick<UpdateNotificationSettingsDto, 'from' | 'to'>): boolean {
  return Number.isInteger(from) && from >= NOTIFY_FROM_MIN && from <= NOTIFY_FROM_MAX
    && Number.isInteger(to) && to >= NOTIFY_TO_MIN && to <= NOTIFY_TO_MAX
    && from < to
}

function toBody(s: NotificationSettingsDto): UpdateNotificationSettingsDto {
  return { from: s.range.from, to: s.range.to, lowBalance: s.lowBalance.enabled, inbox: s.inbox.enabled }
}

/** the settings fields update-settings owns; telegram is left as the cache has it */
function withBody(prev: NotificationSettingsDto, body: UpdateNotificationSettingsDto): NotificationSettingsDto {
  return { ...prev, range: { from: body.from, to: body.to }, lowBalance: { enabled: body.lowBalance }, inbox: { enabled: body.inbox } }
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
 * The newest settings body: a save still in flight wins over the cache, whose
 * optimistic write only lands after a tick, so two quick changes each build
 * on the one before.
 */
export function latestSettings(queryClient: QueryClient): UpdateNotificationSettingsDto | undefined {
  const pending = queryClient.getMutationCache()
    .findAll({ mutationKey: updateSettingsKey, status: 'pending' })
    .sort((a, b) => a.mutationId - b.mutationId)
    .at(-1)
  const cached = queryClient.getQueryData<NotificationSettingsDto>(queryKeys.notificationSettings)
  return (pending?.state.variables as UpdateNotificationSettingsDto | undefined) ?? (cached ? toBody(cached) : undefined)
}

/** Takes the whole settings body, so overlapping saves never send a stale field. */
export function useUpdateNotificationSettings() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationKey: updateSettingsKey,
    scope: { id: 'notification-update-settings' },
    meta: { handlesOwnErrors: true },
    mutationFn: (body: UpdateNotificationSettingsDto) => notificationApi.updateNotificationSettings(body),
    onMutate: async (body) => {
      await queryClient.cancelQueries({ queryKey: queryKeys.notificationSettings })
      queryClient.setQueryData<NotificationSettingsDto>(queryKeys.notificationSettings, (prev) => (prev ? withBody(prev, body) : prev))
    },
    onSuccess: (server) => {
      trackEvent(METRICS.NOTIFICATION_SETTINGS_UPDATE)
      // the rule and the Inbox switch decide which warnings are listed
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
      // a later save is still queued: its optimistic values must stay on screen
      // not telegram: a poll may have stored a newer telegram state meanwhile
      if (queryClient.isMutating({ mutationKey: updateSettingsKey }) <= 1) {
        queryClient.setQueryData<NotificationSettingsDto>(queryKeys.notificationSettings, (prev) => (prev ? withBody(prev, toBody(server)) : server))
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
