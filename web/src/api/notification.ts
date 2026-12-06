import { api, apiUrl } from './client'
import type { Id } from './types'
import type { ChannelLinkDto, NotificationDto, NotificationSettingsDto, UpdateNotificationSettingsDto } from './dto/notification'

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

export async function getNotificationList(): Promise<NotificationDto[]> {
  const response = await api.get<Envelope<{ items: NotificationDto[] }>>(apiUrl('/api/v1/notification/get-notification-list'))
  return response.data.data.items
}

export async function dismissNotification(id: Id): Promise<void> {
  await api.post(apiUrl('/api/v1/notification/dismiss-notification'), { id })
}
