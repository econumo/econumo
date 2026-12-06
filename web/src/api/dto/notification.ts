import type { Id } from '../types'

/** whole hours: notifications are shown and sent in [from:00, to:00) of the user's time zone */
export interface NotificationRangeDto {
  from: number
  to: number
}

export interface NotificationToggleDto {
  enabled: boolean
}

/** update-settings writes every field together */
export interface UpdateNotificationSettingsDto {
  from: number
  to: number
  lowBalance: boolean
  inbox: boolean
}

export interface TelegramPendingLinkDto {
  id: Id
  displayName: string
  expiresAt: string
}

export interface TelegramStatusDto {
  available: boolean
  connected: boolean
  displayName: string
  connectedAt: string
  reconnectNeeded: boolean
  /** the server has not reached the bot yet: available and reconnectNeeded are not settled */
  checking: boolean
  pending: TelegramPendingLinkDto | null
}

export interface NotificationSettingsDto {
  range: NotificationRangeDto
  lowBalance: NotificationToggleDto
  /** off: get-notification-list returns no items */
  inbox: NotificationToggleDto
  telegram: TelegramStatusDto
}

export interface TelegramLinkDto {
  url: string
  expiresAt: string
}

export interface NotificationDto {
  id: Id
  kind: 'low_balance'
  accountId: Id
  accountName: string
  currencyId: Id
  paymentKind: 'transaction' | 'recurring'
  paymentId: Id
  paymentDate: string
  nameKind: 'payment' | 'transfer'
  /** null: a transfer to an account the caller can't see, shown as "Transfer" */
  name: string | null
  amount: string
  needed: string
}
