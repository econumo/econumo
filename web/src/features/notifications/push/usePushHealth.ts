import { useEffect } from 'react'
import { useOnline } from '@/hooks/useOnline'
import { repairPush } from './operations'
import { refreshPushChannel } from './usePushChannel'
import { usePushContext } from './usePushContext'
import { readPushState } from './store'
import { pushSupport } from './support'

// Fires nothing to analytics: a repair is not something the person did.
export function usePushHealth(): void {
  const ctx = usePushContext()
  const online = useOnline()
  const userId = ctx?.userId
  const token = ctx?.token

  useEffect(() => {
    if (!userId || !token || !online || pushSupport() !== 'supported') {
      return
    }
    const s = readPushState(userId)
    if (!s.remembered && !s.pending && !s.pendingRemoval) {
      return
    }
    void repairPush({ userId, token }).finally(() => { void refreshPushChannel() })
  }, [userId, token, online])
}
