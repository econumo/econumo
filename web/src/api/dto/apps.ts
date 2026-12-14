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
  website: string
  access: AppAccess
  notifications: boolean
  launcherText: string
  isGlobal: boolean
  isInstalled: boolean
  isApproved: boolean
  // Set while approved: whether the approval is the server administrator's,
  // and whether it lets the app notify (an administrator may withhold that).
  approvedByOperator: boolean
  notificationsGranted: boolean
  // The app's manifest leaves this server out: it cannot be opened or allowed here.
  notForServer: boolean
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
