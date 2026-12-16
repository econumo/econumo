import type { Id } from '../types'

export type AppPermission = 'read' | 'users' | 'write' | 'import' | 'notifications' | 'ai'

// The order every permission list is shown and sent in.
export const APP_PERMISSIONS: AppPermission[] = ['read', 'users', 'write', 'import', 'notifications', 'ai']
// What the user may withhold at approval and switch later in the app's settings.
export const OPTIONAL_APP_PERMISSIONS: AppPermission[] = ['notifications', 'ai']

export function isOptionalPermission(permission: AppPermission): boolean {
  return OPTIONAL_APP_PERMISSIONS.includes(permission)
}

export function orderedPermissions(permissions: readonly AppPermission[]): AppPermission[] {
  return APP_PERMISSIONS.filter((p) => permissions.includes(p))
}

// Neither write nor import: the app can change nothing.
export function changesNothing(permissions: readonly AppPermission[]): boolean {
  return !permissions.includes('write') && !permissions.includes('import')
}

export interface AppDto {
  id: Id
  name: string
  description: string
  logo: string
  icon: string
  origin: string
  page: string
  website: string
  // What the manifest asks, and what this user's approval grants of it
  // (empty while the app is not approved).
  permissions: AppPermission[]
  granted: AppPermission[]
  launcherText: string
  isGlobal: boolean
  isInstalled: boolean
  isApproved: boolean
  // Set while approved: whether the approval is the server administrator's.
  approvedByOperator: boolean
  // The app's manifest leaves this server out: it cannot be opened or allowed here.
  notForServer: boolean
  notificationSettings: AppNotificationSettingsDto
  hasNotifications: boolean
  // The manifest says the app keeps its code in the browser and serves the reset page.
  offline: boolean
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
  permissions: AppPermission[]
  // '' when the caller has no app at this origin
  existingId: string
}

// permissions: the list the screen showed (the server refuses it once the
// manifest asks for another); grant: the optional ones the user switched on.
export interface AppPermissionChoice {
  permissions: AppPermission[]
  grant: AppPermission[]
  // The two notification switches, stored with a grant of notifications.
  // Never both off: that is no grant.
  notify?: AppNotificationSettingsDto
}

export type InstallAppDto = { id: Id } | ({ url: string } & AppPermissionChoice)

export interface ApproveAppDto extends AppPermissionChoice {
  id: Id
  origin: string
}

// One optional permission switched at a time, so a change made on another
// device to a different permission is not overwritten.
export interface SetAppPermissionsDto {
  id: Id
  permissions: AppPermission[]
  permission: AppPermission
  on: boolean
  // As in AppPermissionChoice, when switching notifications on.
  notify?: AppNotificationSettingsDto
}

export interface IssueAppCodeDto {
  id: Id
  codeChallenge: string
  origin: string
}

export interface IssueAppCodeResultDto {
  code: string
}
