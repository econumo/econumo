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

export type InstallAppDto = { id: Id } | { url: string; access: AppAccess; notifications: boolean }

export interface ApproveAppDto {
  id: Id
  origin: string
  access: AppAccess
  notifications: boolean
}

export interface IssueAppCodeDto {
  id: Id
  codeChallenge: string
  origin: string
}

export interface IssueAppCodeResultDto {
  code: string
}
