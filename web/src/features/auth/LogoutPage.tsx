import { useEffect, useRef } from 'react'
import { useLocation } from 'react-router'
import { LOGOUT_TIMEOUT_MS, logout } from '@/api/user'
import { METRICS, trackEvent } from '@/lib/metrics'
import { noNewSession, retireSession } from '@/lib/retiredSession'
import { startSignOutBudget } from '@/lib/signOutBudget'
import { signOutPush, signOutPushLocal } from '@/features/notifications/push/operations'
import { hasDesktopProfiles } from '@/lib/desktopKey'
import { RouterPage } from '@/app/router-pages'
import { inDesktopShell } from '@/lib/desktopShell'
import { openInBrowser } from '@/lib/desktopBridge'
import { signOutLocally } from './localSignOut'
import { rememberDesktopLogoutUrl } from './oauthQueries'

const PUSH_STEP_MS = 3_000
const LOCAL_PUSH_STEP_MS = 1_000

export function LogoutPage() {
  // Latches the effect body to a single run so a re-render cannot slip in a
  // second logout call or an extra redirect.
  const started = useRef(false)
  // A password reset revokes this session and the same user signs back in; a
  // different user's rows are deleted when the queue loads for them.
  const { state } = useLocation()
  const signOutState = state as { keepPendingWrites?: boolean; resetAppLock?: boolean } | null
  const keepQueue = signOutState?.keepPendingWrites === true
  // The same user signing back in after "Set a password" keeps the app lock;
  // "Forgot PIN" and too many wrong PINs keep the queue but reset the lock.
  const keepAppLock = keepQueue && signOutState?.resetAppLock !== true
  // The desktop app ends every sign-out on the profile chooser.
  const profiles = hasDesktopProfiles()

  useEffect(() => {
    if (started.current) {
      return
    }
    started.current = true
    const opts = { keepPendingWrites: keepQueue, keepAppLock }
    const run = async () => {
      // One synchronous block: no saved app data or request of this session
      // outlives this line, and its logout is counted while the analytics
      // identity is still the outgoing user's.
      const retired = retireSession()
      if (!retired) {
        await signOutLocally({ ...opts, retired })
        window.location.assign(profiles ? RouterPage.PROFILES : RouterPage.LOGIN)
        return
      }
      trackEvent(METRICS.USER_LOGOUT, undefined, { asSession: retired })
      const budget = startSignOutBudget()
      const userId = retired.userId
      const hashes = userId ? ((await budget.bounded(signOutPush({ ...retired, userId }), PUSH_STEP_MS)) ?? []) : []
      const logoutUrl = (await budget.bounded(logout(retired), LOGOUT_TIMEOUT_MS))?.logoutUrl ?? ''
      await budget.bounded(signOutLocally({ ...opts, retired }), budget.left())
      if (userId) {
        await budget.bounded(signOutPushLocal(userId, hashes, noNewSession), LOCAL_PUSH_STEP_MS)
      }
      // A provider that publishes no end-session endpoint (Google, Apple)
      // yields no url, so the local logout above is the whole exit.
      if (logoutUrl && inDesktopShell()) {
        // The provider's session lives in the system browser, not in this window.
        const url = new URL(logoutUrl, window.location.href).href
        const opened = await budget.bounded(openInBrowser(url).then(() => true), budget.left())
        if (!opened) {
          rememberDesktopLogoutUrl(url)
        }
        window.location.assign(RouterPage.LOGIN)
        return
      }
      if (logoutUrl) {
        window.location.assign(logoutUrl)
        return
      }
      window.location.assign(profiles ? RouterPage.PROFILES : RouterPage.LOGIN)
    }
    void run()
  }, [keepQueue, keepAppLock, profiles])

  return null
}
