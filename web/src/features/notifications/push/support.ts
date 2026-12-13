import { backendHost, isDesktop } from '@/lib/config'
import { isIOS } from '@/lib/platform'
import { isStandalone } from '@/features/install/installPrompt'
import { inDesktopShell } from '@/lib/desktopShell'

export type PushSupport = 'supported' | 'ios-install' | 'unsupported'

function ownOrigin(): boolean {
  try {
    return new URL(backendHost()).origin === window.location.origin
  } catch {
    return false
  }
}

export function pushSupport(): PushSupport {
  // neither desktop web view delivers Web Push
  if (!window.isSecureContext || isDesktop() || inDesktopShell() || !ownOrigin()) {
    return 'unsupported'
  }
  // Safari offers no PushManager outside an installed web app, so this check comes before the API probes
  if (isIOS() && !isStandalone()) {
    return 'ios-install'
  }
  const present = 'Notification' in window && 'PushManager' in window && 'serviceWorker' in navigator && 'locks' in navigator
  return present ? 'supported' : 'unsupported'
}

// An older cached worker answers no capabilities message; getRegistration never waits for an
// install the way .ready does.
export async function workerSupportsPush(timeoutMs = 2000): Promise<boolean> {
  try {
    const registration = await navigator.serviceWorker.getRegistration()
    const worker = registration?.active
    if (!worker) {
      return false
    }
    return await new Promise<boolean>((resolve) => {
      const timer = setTimeout(() => resolve(false), timeoutMs)
      const channel = new MessageChannel()
      channel.port1.onmessage = (e: MessageEvent) => {
        clearTimeout(timer)
        resolve(e.data?.push === 1)
      }
      worker.postMessage({ type: 'capabilities' }, [channel.port2])
    })
  } catch {
    return false
  }
}
