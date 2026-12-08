import { useUserData } from '@/features/user/queries'
import { getSessionUserId, getToken } from '@/lib/storage'
import type { PushContext } from './operations'

export function usePushContext(): PushContext | null {
  const { data } = useUserData()
  const userId = data?.id ?? getSessionUserId()
  const token = getToken()
  return userId && token ? { userId, token } : null
}
