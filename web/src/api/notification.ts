import { api, apiUrl } from './client'
import type { RetiredSession } from '@/lib/retiredSession'
import type { Id } from './types'
import type { AddChannelDeviceBody, AddChannelDeviceResult, AppNotificationListDto, ChannelLinkDto, NotificationListDto, NotificationSettingsDto, SendTestNotificationBody, SendTestNotificationResult, UpdateNotificationSettingsDto, UpdateReminderDto } from './dto/notification'

interface Envelope<T> {
  data: T
}

export async function getNotificationSettings(): Promise<NotificationSettingsDto> {
  const response = await api.get<Envelope<NotificationSettingsDto>>(apiUrl('/api/v1/notification/get-settings'))
  return response.data.data
}

export async function updateNotificationSettings(form: UpdateNotificationSettingsDto): Promise<NotificationSettingsDto> {
  const response = await api.post<Envelope<NotificationSettingsDto>>(apiUrl('/api/v1/notification/update-settings'), form)
  return response.data.data
}

export async function updateReminder(form: UpdateReminderDto): Promise<NotificationSettingsDto> {
  const response = await api.post<Envelope<NotificationSettingsDto>>(apiUrl('/api/v1/notification/update-reminder'), form)
  return response.data.data
}

export async function startChannelLink(provider: string): Promise<ChannelLinkDto> {
  const response = await api.post<Envelope<ChannelLinkDto>>(apiUrl('/api/v1/notification/start-channel-link'), { provider })
  return response.data.data
}

export async function confirmChannelLink(provider: string, verificationId: Id, code: string): Promise<void> {
  await api.post(apiUrl('/api/v1/notification/confirm-channel-link'), { provider, verificationId, code })
}

export async function cancelChannelLink(provider: string, verificationId: Id): Promise<void> {
  await api.post(apiUrl('/api/v1/notification/cancel-channel-link'), { provider, verificationId })
}

export async function disconnectChannel(provider: string): Promise<void> {
  await api.post(apiUrl('/api/v1/notification/disconnect-channel'), { provider })
}

export async function getNotificationList(): Promise<NotificationListDto> {
  const response = await api.get<Envelope<Partial<NotificationListDto>>>(apiUrl('/api/v1/notification/get-notification-list'))
  const data = response.data.data
  return { items: data.items ?? [], reminder: data.reminder ?? null, numberFormat: data.numberFormat ?? null }
}

export async function getAppNotificationList(): Promise<AppNotificationListDto> {
  const response = await api.get<Envelope<AppNotificationListDto>>(apiUrl('/api/v1/apps/get-app-notification-list'))
  return response.data.data
}

export async function dismissNotification(id: Id): Promise<void> {
  await api.post(apiUrl('/api/v1/notification/dismiss-notification'), { id })
}

// A push operation holds the push lock while it waits, so no push call may hang indefinitely.
export const PUSH_TIMEOUT_MS = 15000

/** the token a push call was decided under: the client refuses to send it as any other session */
export interface PushAuth {
  token: string
}

export async function addChannelDevice(auth: PushAuth, body: AddChannelDeviceBody): Promise<AddChannelDeviceResult> {
  const response = await api.post<Envelope<AddChannelDeviceResult>>(apiUrl('/api/v1/notification/add-channel-device'), body, { pushToken: auth.token, timeout: PUSH_TIMEOUT_MS })
  return response.data.data
}

export async function removeChannelDevice(auth: PushAuth, body: { provider: 'webpush'; deviceId: Id }): Promise<void> {
  await api.post(apiUrl('/api/v1/notification/remove-channel-device'), body, { pushToken: auth.token, timeout: PUSH_TIMEOUT_MS })
}

export async function removeChannelDeviceRetired(retired: RetiredSession, deviceId: Id): Promise<void> {
  await api.post(`${retired.base}/api/v1/notification/remove-channel-device`, { provider: 'webpush', deviceId }, {
    retired: { token: retired.token, base: retired.base, push: true },
    timeout: PUSH_TIMEOUT_MS,
  })
}

export async function getPushSettings(auth: PushAuth): Promise<NotificationSettingsDto> {
  const response = await api.get<Envelope<NotificationSettingsDto>>(apiUrl('/api/v1/notification/get-settings'), { pushToken: auth.token, timeout: PUSH_TIMEOUT_MS })
  return response.data.data
}

// the server gives up on the provider after 10 s
export const TEST_SEND_TIMEOUT_MS = 20000

/** a push test needs auth: without it the guard refuses to send it at all */
export async function sendTestNotification(body: SendTestNotificationBody, auth?: PushAuth): Promise<SendTestNotificationResult> {
  const config = body.provider === 'webpush' ? { pushToken: auth?.token ?? '', timeout: TEST_SEND_TIMEOUT_MS } : { timeout: TEST_SEND_TIMEOUT_MS }
  const response = await api.post<Envelope<SendTestNotificationResult>>(apiUrl('/api/v1/notification/send-test-notification'), body, config)
  return response.data.data
}
