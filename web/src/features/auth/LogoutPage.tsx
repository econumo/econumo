import { useEffect, useRef } from 'react'
import { useLocation } from 'react-router'
import { logout } from '@/api/user'
import { queryClient } from '@/app/queryClient'
import { endAppsSession } from '@/features/apps/session'
import { clearPendingWrites } from '@/features/pendingWrites/store'
import { resetAnalyticsIdentity } from '@/lib/analytics'
import { METRICS, trackEvent } from '@/lib/metrics'
import { clearPersistedQueryCache } from '@/lib/queryPersist'
import { getSessionUserId, getToken, hasToken, removeToken } from '@/lib/storage'
import { queryKeys } from '@/app/queryKeys'
import type { CurrentUserDto } from '@/api/dto/user'
import { signOutPush, signOutPushLocal } from '@/features/notifications/push/operations'
import { clearConfig } from '@/features/appLock/config'
import { hasDesktopProfiles } from '@/lib/desktopKey'
import { RouterPage } from '@/app/router-pages'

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
    const signOutLocally = () => {
      removeToken()
      endAppsSession(queryClient)
      if (!keepAppLock) {
        clearConfig()
      }
    }
    const clearLocalData = () => Promise.all([clearPersistedQueryCache(), keepQueue ? undefined : clearPendingWrites()])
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
        // must run after the logout event above, so it still carries the outgoing identity
        resetAnalyticsIdentity()
        signOutLocally()
        if (userId) {
          await Promise.race([signOutPushLocal(userId, hashes), new Promise((resolve) => setTimeout(resolve, 1000))])
        }
        await clearLocalData()
        // A provider that publishes no end-session endpoint (Google, Apple)
        // yields no url, so the local logout above is the whole exit.
        if (logoutUrl) {
          window.location.assign(logoutUrl)
          return
        }
      } else {
        signOutLocally()
        await clearLocalData()
      }
      window.location.assign(profiles ? RouterPage.PROFILES : RouterPage.LOGIN)
    }
    void run()
  }, [keepQueue, keepAppLock, profiles])

  return null
}
