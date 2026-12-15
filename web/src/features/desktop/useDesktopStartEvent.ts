import { useEffect } from 'react'
import { desktopChannel, isDesktop } from '@/lib/config'
import { inDesktopShell } from '@/lib/desktopShell'
import { METRICS, trackEvent } from '@/lib/metrics'
import { useUserData } from '@/features/user/queries'

const CLOUD_SENT_KEY = 'econumo.desktop-cloud-start-sent'
const LOCAL_SENT_KEY = 'econumo.desktop-local-start-sent'

function sendOnce(key: string, send: () => void): void {
  try {
    if (localStorage.getItem(key) === '1') {
      return
    }
    localStorage.setItem(key, '1')
  } catch {
    // without storage every start would count as the first
    return
  }
  send()
}

// The first signed-in start of the desktop app, local or Cloud: the two never both count for
// one window. It waits for the user so the analytics opt-out mirror is current.
export function useDesktopStartEvent(): void {
  const { data: user } = useUserData()
  const signedIn = user !== undefined
  useEffect(() => {
    if (!signedIn) {
      return
    }
    if (isDesktop()) {
      sendOnce(LOCAL_SENT_KEY, () => trackEvent(METRICS.DESKTOP_LOCAL))
    } else if (inDesktopShell()) {
      sendOnce(CLOUD_SENT_KEY, () => trackEvent(METRICS.DESKTOP_CLOUD, { channel: desktopChannel() }))
    }
  }, [signedIn])
}
