import { useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { useLocation } from 'react-router'
import { logout } from '@/api/user'
import { clearPendingWrites } from '@/features/pendingWrites/store'
import { resetAnalyticsIdentity } from '@/lib/analytics'
import { METRICS, trackEvent } from '@/lib/metrics'
import { clearPersistedQueryCache } from '@/lib/queryPersist'
import { getSessionUserId, hasToken, removeToken } from '@/lib/storage'
import { clearUserConfig } from '@/features/appLock/config'
import { hasDesktopProfiles } from '@/lib/desktopKey'
import { RouterPage } from '@/app/router-pages'

export function LogoutPage() {
  const { t } = useTranslation()
  // Latches the effect body to a single run so a re-render cannot slip in a
  // second logout call or an extra redirect.
  const started = useRef(false)
  // A password reset revokes this session and the same user signs back in; a
  // different user's rows are deleted when the queue loads for them.
  const { state } = useLocation()
  const signOutState = state as { keepPendingWrites?: boolean; resetAppLock?: boolean; lockUserId?: string | null; switchProfile?: boolean } | null
  const keepQueue = signOutState?.keepPendingWrites === true
  // A sign-out keeps the user's app lock for their next sign-in; "Forgot PIN"
  // and too many wrong PINs keep the queue but reset the lock.
  const resetAppLock = signOutState?.resetAppLock === true
  // The lock screen names its user: the session may be gone before this page mounts.
  const lockedUserId = signOutState?.lockUserId ?? null
  // The desktop app's "Switch profile" is this sign-out, ending on the profile chooser.
  const profiles = hasDesktopProfiles()
  const switching = profiles && signOutState?.switchProfile === true

  useEffect(() => {
    if (started.current) {
      return
    }
    started.current = true
    // Read before any request: a 401 elsewhere may remove the session meanwhile.
    // A session that never recorded its user was shown the device lock.
    const lockUser = getSessionUserId() ?? lockedUserId
    const deviceLock = lockUser === null && hasToken()
    const signOutLocally = () => {
      removeToken()
      if (resetAppLock && (lockUser !== null || deviceLock)) {
        clearUserConfig(lockUser)
      }
    }
    const clearLocalData = () => Promise.all([clearPersistedQueryCache(), keepQueue ? undefined : clearPendingWrites()])
    const run = async () => {
      let logoutUrl = ''
      if (hasToken()) {
        const res = await logout().catch(() => undefined)
        if (res) {
          logoutUrl = res.logoutUrl
        }
        // the tail flush rides the visibilitychange beacon across the redirect
        trackEvent(switching ? METRICS.PROFILE_SWITCH : METRICS.USER_LOGOUT)
        // must run after the logout event above, so it still carries the outgoing identity
        resetAnalyticsIdentity()
        signOutLocally()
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
  }, [keepQueue, resetAppLock, lockedUserId, profiles, switching])

  return switching ? (
    <p role="status" className="sr-only">
      {t('profiles.switch.pending')}
    </p>
  ) : null
}
