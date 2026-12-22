import type { Id } from '../types'
import type { AppPermission } from './apps'

export interface AuthorizationRequestDto {
  clientId: string
  redirectUri: string
  responseType: string
  codeChallenge: string
  codeChallengeMethod: string
  resource: string
  scope: string
  state: string
}

// appApproval is the one the consent page was shown: the server refuses another.
export interface ApproveAuthorizationDto extends AuthorizationRequestDto {
  appApproval: string
}

export interface AuthorizationRequestResultDto {
  clientName: string
  redirectHost: string
  isLoopback: boolean
  isGlobal: boolean
  scope: 'mcp' | 'read' | 'app_mcp'
  errorRedirectUrl: string
  // The app an assistant asks to use, with what the user granted it; "" and empty for
  // Econumo itself.
  appName: string
  appId: string
  // Where an app the user installed by address comes from; "" for an official one.
  // An older server's answer lacks the field.
  appHost?: string
  appPermissions: AppPermission[]
  appApproval: string
  // false: the user must open the app in Econumo first.
  appReady: boolean
}

export interface AuthorizationDecisionDto {
  redirectUrl: string
}

export interface ConnectedAppDto {
  id: Id
  clientName: string
  redirectHost: string
  isLoopback: boolean
  isGlobal: boolean
  createdAt: string
  lastUsedAt: string
  clientId: Id
  isEmbeddable: boolean
  // Uninstalling asks the app to delete the user's data.
  deletesData: boolean
  // The app an assistant is connected to; "" for Econumo itself.
  resourceName: string
}
