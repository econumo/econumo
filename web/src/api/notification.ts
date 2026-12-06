import { api, apiUrl } from './client'
import type { Id } from './types'
import type { NotificationDto, NotificationSettingsDto, TelegramLinkDto, UpdateNotificationSettingsDto } from './dto/notification'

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

export async function createTelegramLink(): Promise<TelegramLinkDto> {
  const response = await api.post<Envelope<TelegramLinkDto>>(apiUrl('/api/v1/notification/create-telegram-link'))
  return response.data.data
}

export async function confirmTelegramLink(pairingId: Id, code: string): Promise<void> {
  await api.post(apiUrl('/api/v1/notification/confirm-telegram-link'), { pairingId, code })
}

export async function cancelTelegramLink(pairingId: Id): Promise<void> {
  await api.post(apiUrl('/api/v1/notification/cancel-telegram-link'), { pairingId })
}

export async function disconnectTelegram(): Promise<void> {
  await api.post(apiUrl('/api/v1/notification/disconnect-telegram'))
}

export async function getNotificationList(): Promise<NotificationDto[]> {
  const response = await api.get<Envelope<{ items: NotificationDto[] }>>(apiUrl('/api/v1/notification/get-notification-list'))
  return response.data.data.items
}

export async function dismissNotification(id: Id): Promise<void> {
  await api.post(apiUrl('/api/v1/notification/dismiss-notification'), { id })
}
