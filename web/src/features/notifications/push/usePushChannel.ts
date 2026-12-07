import { useCallback, useEffect, useRef, useState } from 'react'
import type { WebPushChannelDto } from '@/api/dto/notification'
import { getToken } from '@/lib/storage'
import { fetchPushChannel } from './operations'

export interface HeldPushChannel {
  channel: WebPushChannelDto | null
}

// Memory only: a persisted copy of the settings could say push is available when the guarded read
// would not.
export function usePushChannel(): { held: HeldPushChannel | undefined; refresh: () => Promise<void> } {
  const [held, setHeld] = useState<HeldPushChannel | undefined>(undefined)
  const seq = useRef(0)
  const alive = useRef(true)

  const refresh = useCallback(async () => {
    const token = getToken()
    if (!token) {
      return
    }
    const mine = ++seq.current
    const result = await fetchPushChannel({ token })
    if (alive.current && mine === seq.current && result.ok && getToken() === token) {
      setHeld({ channel: result.channel })
    }
  }, [])

  useEffect(() => {
    alive.current = true
    void refresh()
    return () => {
      alive.current = false
    }
  }, [refresh])

  return { held, refresh }
}
