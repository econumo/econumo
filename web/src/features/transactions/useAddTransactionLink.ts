import { useEffect } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { getUserData } from '@/api/user'
import { useUiStore } from '@/app/uiStore'
import { addTransactionLink, clearPostLoginRedirect, rememberPostLoginRedirect } from '@/features/authserver/postLoginRedirect'
import { useAppLock } from '@/features/appLock/lockStore'
import { useOnline } from '@/hooks/useOnline'
import { getToken } from '@/lib/storage'
import { METRICS, trackEvent } from '@/lib/metrics'

// A reminder's push or Telegram link (`/?add=transaction&src=…`) opens the
// transaction form. The app boots on the persisted cache, whose user proves
// nothing about the session, so the form waits for a user fetch sent with the
// current token: an expired one answers 401, the interceptor sends the user to
// sign in, and the remembered link brings them back here.
export function useAddTransactionLink(): void {
  const location = useLocation()
  const navigate = useNavigate()
  const { locked } = useAppLock()
  // a link tapped offline is tried again once the connection is back
  const online = useOnline()
  const link = addTransactionLink(location.pathname + location.search)
  const linkPath = link?.path ?? null

  useEffect(() => {
    if (linkPath === null) {
      return
    }
    rememberPostLoginRedirect(linkPath)
    const token = getToken()
    if (locked || !online || !token) {
      return
    }
    let cancelled = false
    getUserData().then(
      () => {
        if (cancelled || getToken() !== token) {
          return
        }
        cancelled = true
        const source = addTransactionLink(linkPath)!.source
        clearPostLoginRedirect()
        const search = new URLSearchParams(location.search)
        search.delete('add')
        search.delete('src')
        const rest = search.toString()
        navigate({ pathname: location.pathname, search: rest ? `?${rest}` : '', hash: location.hash }, { replace: true })
        useUiStore.getState().openTransactionModal({})
        trackEvent(METRICS.NOTIFICATION_REMINDER_OPEN, { source })
      },
      () => {
        // a 401 is the interceptor's; a failure leaves the link for a reconnect or the next visit
      },
    )
    return () => {
      cancelled = true
    }
  }, [linkPath, locked, online, location.pathname, location.search, location.hash, navigate])
}
