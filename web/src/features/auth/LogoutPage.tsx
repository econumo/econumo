import { useEffect, useRef } from 'react'
import { useLocation } from 'react-router'
import { logout } from '@/api/user'
import { METRICS, trackEvent } from '@/lib/metrics'
import { getSessionUserId, getToken, hasToken } from '@/lib/storage'
import { queryClient } from '@/app/queryClient'
import { queryKeys } from '@/app/queryKeys'
import type { CurrentUserDto } from '@/api/dto/user'
import { signOutPush, signOutPushLocal } from '@/features/notifications/push/operations'
import { hasDesktopProfiles } from '@/lib/desktopKey'
import { RouterPage } from '@/app/router-pages'
import { inDesktopShell } from '@/lib/desktopShell'
import { openInBrowser } from '@/lib/desktopBridge'
import { signOutLocally } from './localSignOut'
import { rememberDesktopLogoutUrl } from './oauthQueries'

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
      let logoutUrl = ''
      if (hasToken()) {
        // before anything is cleared: push cleanup needs both
        const token = getToken()
        const userId = getSessionUserId() ?? queryClient.getQueryData<CurrentUserDto>(queryKeys.user)?.id ?? null
        const hashes = token && userId ? await signOutPush({ userId, token }) : []
        const res = await logout().catch(() => undefined)
        if (res) {
          logoutUrl = res.logoutUrl
        }
        // the tail flush rides the visibilitychange beacon across the redirect
        trackEvent(METRICS.USER_LOGOUT)
        // must run after the logout event above, so the event still carries the outgoing identity
        await signOutLocally(opts)
        if (userId) {
          await Promise.race([signOutPushLocal(userId, hashes), new Promise((resolve) => setTimeout(resolve, 1000))])
        }
        // A provider that publishes no end-session endpoint (Google, Apple)
        // yields no url, so the local logout above is the whole exit.
        if (logoutUrl && inDesktopShell()) {
          // The provider's session lives in the system browser, not in this window.
          const url = new URL(logoutUrl, window.location.href).href
          await openInBrowser(url).catch(() => rememberDesktopLogoutUrl(url))
          window.location.assign(RouterPage.LOGIN)
          return
        }
        if (logoutUrl) {
          window.location.assign(logoutUrl)
          return
        }
      } else {
        await signOutLocally(opts)
      }
      window.location.assign(profiles ? RouterPage.PROFILES : RouterPage.LOGIN)
    }
    void run()
  }, [keepQueue, keepAppLock, profiles])

  return null
}
