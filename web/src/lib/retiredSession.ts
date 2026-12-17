import type { CurrentUserDto } from '@/api/dto/user'
import { queryClient } from '@/app/queryClient'
import { queryKeys } from '@/app/queryKeys'
import { endSessionAuthority, removeAllStopKeys } from '@/features/apps/appKeys'
import { backendHost } from './config'
import { getSessionUserId, getToken, removeToken } from './storage'

export interface RetiredSession {
  token: string
  userId: string | null
  base: string
}

function cachedUserId(): string | null {
  try {
    return queryClient.getQueryData<CurrentUserDto>(queryKeys.user)?.id ?? null
  } catch {
    return null
  }
}

// Synchronous, before any request of a sign-out: from here on no saved app
// data is usable for the session, and the session's own requests carry the
// captured token to the captured server.
export function retireSession(): RetiredSession | null {
  const token = getToken()
  const userId = getSessionUserId() ?? cachedUserId()
  const base = backendHost()
  removeAllStopKeys()
  endSessionAuthority()
  removeToken()
  return token === null ? null : { token, userId, base }
}

// A sign-out's steps after its awaits run only while no session was stored since its retirement.
export function noNewSession(): boolean {
  return getToken() === null
}
