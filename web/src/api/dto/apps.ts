import type { Id } from '../types'

export type AppAccess = 'read' | 'write'

export interface AppDto {
  id: Id
  name: string
  description: string
  logo: string
  icon: string
  origin: string
  page: string
  settings: string
  website: string
  access: AppAccess
  notifications: boolean
  launcherText: string
  isGlobal: boolean
  isInstalled: boolean
  isApproved: boolean
  notificationSettings: AppNotificationSettingsDto
  hasNotifications: boolean
}

export interface AppNotificationSettingsDto {
  send: boolean
  dot: boolean
}

export interface SetAppNotificationsDto {
  id: Id
  send: boolean
  dot: boolean
}

export interface AppPreviewDto {
  origin: string
  name: string
  description: string
  logo: string
  icon: string
  website: string
  access: AppAccess
  notifications: boolean
  // '' when the caller has no app at this origin
  existingId: string
}

// notificationsAcknowledged: the screen showed that the app may send
// notifications; without it the server grants none.
export type InstallAppDto = ({ id: Id } | { url: string; access: AppAccess; notifications: boolean }) & { notificationsAcknowledged?: boolean }

export interface ApproveAppDto {
  id: Id
  origin: string
  access: AppAccess
  notifications: boolean
  notificationsAcknowledged?: boolean
}

export interface IssueAppCodeDto {
  id: Id
  codeChallenge: string
  origin: string
}

export interface IssueAppCodeResultDto {
  code: string
}

export type AppActivityItemDto =
  | { type: 'write'; clientId: Id; appName: string; subject: string; verb: string; day: string; at: string; outcome: 'ok' | 'refused' | 'failed'; count: number; counts: null; link: { type: 'account'; id: Id } | null }
  | { type: 'reads'; clientId: Id; appName: string; subject: string; verb: string; day: string; at: string; outcome: null; count: number; counts: { ok: number; refused: number; failed: number }; link: null }

export interface AppActivityListDto {
  items: AppActivityItemDto[]
  apps: { id: Id; name: string }[]
  timezone: string
  nextCursor: string | null
}
