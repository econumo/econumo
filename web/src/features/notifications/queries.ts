import { useIsMutating, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import type { Query, QueryClient } from '@tanstack/react-query'
import { isAxiosError, isCancel } from 'axios'
import { toast } from 'sonner'
import * as notificationApi from '@/api/notification'
import type { Id } from '@/api/types'
import type { InboxChannelDto, NotificationChannelDto, NotificationDto, NotificationListDto, NotificationSettingsDto, SendTestNotificationBody, UpdateNotificationSettingsDto, UpdateReminderDto } from '@/api/dto/notification'
import i18n from '@/app/i18n'
import { queryKeys } from '@/app/queryKeys'
import { currentSession, isSameSession } from '@/features/apps/session'
import { METRICS, trackEvent } from '@/lib/metrics'
import { toastWriteError } from '@/lib/apiError'
import { retryPolicy } from '@/lib/appQueryClient'
import { getToken } from '@/lib/storage'

export const NOTIFY_FROM_MIN = 5
export const NOTIFY_FROM_MAX = 22
export const NOTIFY_TO_MIN = 6
export const NOTIFY_TO_MAX = 23

export function rangeValid({ from, to }: Pick<UpdateNotificationSettingsDto, 'from' | 'to'>): boolean {
  return Number.isInteger(from) && from >= NOTIFY_FROM_MIN && from <= NOTIFY_FROM_MAX
    && Number.isInteger(to) && to >= NOTIFY_TO_MIN && to <= NOTIFY_TO_MAX
    && from < to
}

export function isInboxChannel(channel: NotificationChannelDto): channel is InboxChannelDto {
  return channel.provider === 'inbox'
}

export function channelOf<P extends string>(s: NotificationSettingsDto | undefined, provider: P) {
  return s?.channels.find((c) => c.provider === provider) as Extract<NotificationChannelDto, { provider: P }> | undefined
}

function toBody(s: NotificationSettingsDto): UpdateNotificationSettingsDto {
  // a server that lists no Inbox entry still takes the switch: keep the default
  const inbox = s.channels.find(isInboxChannel)?.enabled ?? true
  return { from: s.range.from, to: s.range.to, lowBalance: s.lowBalance.enabled, inbox }
}

/** the settings fields update-settings owns; link channels are left as the cache has them */
function withBody(prev: NotificationSettingsDto, body: UpdateNotificationSettingsDto): NotificationSettingsDto {
  return {
    ...prev,
    range: { from: body.from, to: body.to },
    lowBalance: { enabled: body.lowBalance },
    channels: prev.channels.map((c) => (isInboxChannel(c) ? { ...c, enabled: body.inbox } : c)),
  }
}

type SettingsQuery = Query<NotificationSettingsDto, Error, NotificationSettingsDto, readonly unknown[]>

export function useNotificationSettings(refetchInterval?: (query: SettingsQuery) => number | false, enabled = true) {
  return useQuery({
    queryKey: queryKeys.notificationSettings,
    queryFn: notificationApi.getNotificationSettings,
    refetchInterval,
    enabled,
  })
}

const updateSettingsKey = ['updateNotificationSettings'] as const
const updateReminderKey = ['updateNotificationReminder'] as const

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
      const started = currentSession()
      await queryClient.cancelQueries({ queryKey: queryKeys.notificationSettings })
      queryClient.setQueryData<NotificationSettingsDto>(queryKeys.notificationSettings, (prev) => (prev ? withBody(prev, body) : prev))
      return started
    },
    onSuccess: (server, _body, started) => {
      trackEvent(METRICS.NOTIFICATION_SETTINGS_UPDATE)
      // the rule and the Inbox switch decide which warnings are listed
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
      if (isSameSession(started)) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.appNotifications })
      }
      // a later save is still queued: its optimistic values must stay on screen
      // not the link channels: a poll may have stored a newer state of theirs meanwhile
      if (queryClient.isMutating({ mutationKey: updateSettingsKey }) <= 1) {
        // the server re-clamps the reminder hour into a changed range
        const reminder = queryClient.isMutating({ mutationKey: updateReminderKey }) === 0 ? server.reminder : undefined
        queryClient.setQueryData<NotificationSettingsDto>(queryKeys.notificationSettings, (prev) => {
          if (!prev) return server
          const next = withBody(prev, toBody(server))
          return reminder ? { ...next, reminder } : next
        })
      }
    },
    onError: (err) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.notificationSettings })
      toastWriteError(err)
    },
  })
}

export type ReminderSource = 'settings' | 'onboarding'

export type UpdateReminderVariables = UpdateReminderDto & { source?: ReminderSource }

/**
 * Sends only the edited field, so another device's low-balance or range change
 * stands; the settings body never carries the reminder.
 */
export function useUpdateReminder() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationKey: updateReminderKey,
    scope: { id: 'notification-update-reminder' },
    meta: { handlesOwnErrors: true },
    mutationFn: ({ reminder, reminderHour }: UpdateReminderVariables) => notificationApi.updateReminder({ reminder, reminderHour }),
    onMutate: async ({ reminder, reminderHour }) => {
      await queryClient.cancelQueries({ queryKey: queryKeys.notificationSettings })
      const was = queryClient.getQueryData<NotificationSettingsDto>(queryKeys.notificationSettings)?.reminder
      queryClient.setQueryData<NotificationSettingsDto>(queryKeys.notificationSettings, (prev) => {
        if (!prev?.reminder) return prev
        return { ...prev, reminder: { ...prev.reminder, enabled: reminder ?? prev.reminder.enabled, hour: reminderHour ?? prev.reminder.hour } }
      })
      return { was }
    },
    onSuccess: (server, { source }, context) => {
      // the server's answer decides: an unchanged switch (another device got there first) fires nothing
      if (server.reminder && context?.was && server.reminder.enabled !== context.was.enabled) {
        trackEvent(server.reminder.enabled ? METRICS.NOTIFICATION_REMINDER_ON : METRICS.NOTIFICATION_REMINDER_OFF, { source: source ?? 'settings' })
      }
      if (server.reminder && context?.was && server.reminder.hour !== context.was.hour) trackEvent(METRICS.NOTIFICATION_REMINDER_HOUR)
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
      if (queryClient.isMutating({ mutationKey: updateReminderKey }) <= 1) {
        queryClient.setQueryData<NotificationSettingsDto>(queryKeys.notificationSettings, (prev) => (prev ? { ...prev, reminder: server.reminder ?? prev.reminder } : server))
      }
    },
    onError: (err) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.notificationSettings })
      toastWriteError(err)
    },
  })
}

export function useStartChannelLink() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: (provider: string) => notificationApi.startChannelLink(provider),
    // restarts the settings polling a locally expired verification stopped
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.notificationSettings })
    },
    onError: toastWriteError,
  })
}

export function useConfirmChannelLink() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ provider, verificationId, code }: { provider: string; verificationId: Id; code: string }) =>
      notificationApi.confirmChannelLink(provider, verificationId, code),
    onSuccess: (_res, { provider }) => {
      trackEvent(METRICS.NOTIFICATION_CHANNEL_CONNECT, { provider })
    },
    // five wrong codes delete the verification: the page must learn that too
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.notificationSettings }),
  })
}

export function useCancelChannelLink() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ provider, verificationId }: { provider: string; verificationId: Id }) =>
      notificationApi.cancelChannelLink(provider, verificationId),
    onError: toastWriteError,
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.notificationSettings }),
  })
}

export function useDisconnectChannel() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: (provider: string) => notificationApi.disconnectChannel(provider),
    onSuccess: (_res, provider) => {
      trackEvent(METRICS.NOTIFICATION_CHANNEL_DISCONNECT, { provider })
    },
    onError: toastWriteError,
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.notificationSettings }),
  })
}

export interface SendTestVariables {
  body: SendTestNotificationBody
  /** the session the test was asked under: a push test is sent only as it, and no outcome is shown to another */
  token: string | null
}

function isTimeout(err: unknown): boolean {
  return isAxiosError(err) && (err.code === 'ECONNABORTED' || err.code === 'ETIMEDOUT')
}

const sendTestKey = ['sendTestNotification'] as const

/** the server runs one test per user at a time: every Send test waits for any test in flight */
export function useTestInFlight(): boolean {
  return useIsMutating({ mutationKey: sendTestKey }) > 0
}

/** onRefused reads a channel held outside the settings query again (the push channel) */
export function useSendTestNotification(onRefused?: () => void) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationKey: sendTestKey,
    meta: { handlesOwnErrors: true, skipInvalidate: true },
    mutationFn: ({ body, token }: SendTestVariables) =>
      notificationApi.sendTestNotification(body, body.provider === 'webpush' && token ? { token } : undefined),
    onSuccess: ({ result }, { body, token }) => {
      if (getToken() !== token) return
      if (result === 'sent') {
        toast.success(i18n.t('notifications.settings.test_sent'))
        trackEvent(METRICS.NOTIFICATION_TEST_SENT, { provider: body.provider })
      } else if (result === 'unreachable') {
        toast.error(body.provider === 'telegram'
          ? i18n.t('notifications.settings.test_unreachable_telegram')
          : i18n.t('notifications.settings.test_unreachable_push'))
      } else {
        toast.error(i18n.t('notifications.settings.test_failed'))
      }
    },
    onError: (err, { token }) => {
      // a canceled push test never left: its session or the API origin no longer matched
      if (getToken() !== token || isCancel(err)) return
      if (isTimeout(err)) {
        toast.error(i18n.t('notifications.settings.test_failed'))
        return
      }
      // the envelope carries no catalogue code to single out not connected or not offered, and a fresh read is harmless otherwise
      if (isAxiosError(err) && err.response?.status === 400) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.notificationSettings })
        onRefused?.()
      }
      toastWriteError(err)
    },
  })
}

// A 404 is an older server without the route: asking again cannot help.
function isNotFound(error: unknown): boolean {
  return isAxiosError(error) && error.response?.status === 404
}

function notificationListRetry(failureCount: number, error: unknown): boolean {
  return !isNotFound(error) && retryPolicy(failureCount, error)
}

// A build before the number format cached the bare item array, and the cache outlives an upgrade.
function toNotificationList(data: NotificationListDto | NotificationDto[]): NotificationListDto {
  return Array.isArray(data) ? { items: data, reminder: null, numberFormat: null } : { items: data.items, reminder: data.reminder ?? null, numberFormat: data.numberFormat ?? null }
}

export function useNotificationList() {
  return useQuery<NotificationListDto | NotificationDto[], Error, NotificationListDto>({
    queryKey: queryKeys.notifications,
    queryFn: notificationApi.getNotificationList,
    select: toNotificationList,
    refetchOnWindowFocus: true,
    // paused while the app is in the background (refetchIntervalInBackground is off)
    refetchInterval: (query) => (isNotFound(query.state.error) ? false : 60_000),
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
      queryClient.setQueryData<NotificationListDto | NotificationDto[]>(queryKeys.notifications, (prev) => {
        if (prev === undefined) return prev
        const list = toNotificationList(prev)
        return { ...list, items: list.items.filter((n) => n.id !== id), reminder: list.reminder?.id === id ? null : list.reminder }
      })
    },
    onError: toastWriteError,
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.notifications }),
  })
}
