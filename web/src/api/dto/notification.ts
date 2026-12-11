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

/** the daily reminder: update-reminder writes only the fields it is given */
export interface UpdateReminderDto {
  reminder?: boolean
  reminderHour?: number
}

export interface NotificationReminderDto {
  enabled: boolean
  hour: number
  /** why it cannot fire now: '' (or absent) = it can */
  paused?: '' | 'readonly' | 'noAccount' | null
}

export interface ChannelPendingLinkDto {
  id: Id
  displayName: string
  expiresAt: string
}

/** every channel entry: the provider decides the rest of its fields */
export interface NotificationChannelBaseDto {
  provider: string
  /** toggle: switched with update-settings; link: connected through the *-channel-link routes; device: enrolled per browser */
  kind: string
}

export interface InboxChannelDto extends NotificationChannelBaseDto {
  provider: 'inbox'
  kind: 'toggle'
  toggleable: boolean
  /** off: get-notification-list returns no items */
  enabled: boolean
}

export interface TelegramChannelDto extends NotificationChannelBaseDto {
  provider: 'telegram'
  kind: 'link'
  available: boolean
  /** the server has not reached the bot yet: available and reconnectNeeded are not settled */
  checking: boolean
  connected: boolean
  reconnectNeeded: boolean
  displayName: string
  connectedAt: string
  pending: ChannelPendingLinkDto | null
}

export interface PushDeviceDto {
  id: Id
  label: string
  connectedAt: string
  state: 'active' | 'signedOut' | 'expired' | 'repair'
  /** the device row this browser session was enrolled as */
  thisSession: boolean
}

export interface WebPushChannelDto extends NotificationChannelBaseDto {
  provider: 'webpush'
  kind: 'device'
  available: boolean
  /** base64url VAPID key; empty unless push is offered */
  publicKey: string
  devices: PushDeviceDto[]
}

export interface AddChannelDeviceBody {
  provider: 'webpush'
  publicKey: string
  subscription: { endpoint: string; keys: { p256dh: string; auth: string } }
  label: string
  replaces?: Id
}

export type AddChannelDeviceResult =
  | { result: 'ok'; device: PushDeviceDto }
  | { result: 'keyChanged' | 'taken' | 'replacedGone' }

/** deviceId names the push device and is read only for webpush */
export interface SendTestNotificationBody {
  provider: 'telegram' | 'webpush'
  deviceId?: Id
}

/** unreachable: the provider says the destination no longer takes messages; failed: any other outcome */
export interface SendTestNotificationResult {
  result: 'sent' | 'unreachable' | 'failed'
}

/** a provider this build does not know yet arrives as the base shape and is not shown */
export type NotificationChannelDto = InboxChannelDto | TelegramChannelDto | WebPushChannelDto | NotificationChannelBaseDto

export interface NotificationSettingsDto {
  range: NotificationRangeDto
  lowBalance: NotificationToggleDto
  /** absent from a settings read an older build cached or an older server sent */
  reminder?: NotificationReminderDto
  /** the Inbox first, then the external channels the server offers or the user still has a link to */
  channels: NotificationChannelDto[]
}

export interface ChannelLinkDto {
  provider: string
  /** what the user opens to continue, for providers that have one */
  url?: string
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
  /** absent from a list an older build cached or an older server sent */
  currencySymbol?: string
  currencyCode?: string
}

export interface NotificationReminderCardDto {
  id: Id
  date: string
  /** UTC server datetime after which the card is no longer worth showing */
  expiresAt: string
}

export interface NotificationListDto {
  items: NotificationDto[]
  /** today's open daily reminder, never part of items; absent from an older cached list */
  reminder?: NotificationReminderCardDto | null
  /** the stored number format the push text uses; null: none stored */
  numberFormat: string | null
}

export interface AppNotificationDto {
  id: Id
  appId: Id
  text: string
  path: string
  expiresAt: string
}

export interface AppNotificationAppDto {
  name: string
  logo: string
  icon: string
}

export interface AppNotificationListDto {
  items: AppNotificationDto[]
  apps: Record<string, AppNotificationAppDto>
}
