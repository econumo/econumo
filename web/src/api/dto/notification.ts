import type { Id } from '../types'

export interface LowBalanceSettingsDto {
  enabled: boolean
  days: number
  hour: number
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
  lowBalance: LowBalanceSettingsDto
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
