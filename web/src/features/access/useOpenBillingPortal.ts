import { useMutation } from '@tanstack/react-query'
import { toast } from 'sonner'
import { createBillingLink } from '@/api/user'
import type { Id } from '@/api/types'
import { apiErrorMessage } from '@/lib/apiError'
import { METRICS, billingAnalyticsFragment, trackEvent } from '@/lib/metrics'
import { UserOptions } from '@/api/dto/user'
import { userOption, useUserData } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import { servesSelectedBackend } from '@/lib/selectedBackend'
import { activeConfig } from '@/features/appLock/config'
import { desktopChannel } from '@/lib/config'
import { useBillingPortalStore } from './billingPortalStore'

// The one place that opens the billing portal (banner, settings, connections).
// It shows in BillingPortalDialog over the app. A page pointed at another
// backend, and the dialog's own "Open in new tab", use a tab: window.open must
// then happen synchronously inside the click gesture or popup blockers eat it,
// so a blank tab opens first and is pointed at the minted link. Every open
// mints a fresh link: a handoff link expires minutes after it is minted.
// With the app lock on, the portal also opens in a tab: the lock replaces the
// app, frame included, when the page is hidden, which would drop a checkout
// left for a bank app's 3-D Secure.
export function useOpenBillingPortal() {
  const mutation = useMutation({ meta: { handlesOwnErrors: true }, mutationFn: (forUserId?: Id) => createBillingLink(forUserId) })
  const { data: user } = useUserData()
  const online = useOnline()
  const show = useBillingPortalStore((s) => s.show)
  return {
    pending: mutation.isPending,
    /** the link is minted by the server: not offered offline */
    disabled: mutation.isPending || !online,
    open: (forUserId?: Id, options: { inTab?: boolean; onOpened?: () => void } = {}) => {
      // the Mac App Store window may open no purchase, whatever control asked
      if (desktopChannel() === 'mas') {
        return
      }
      const inTab = options.inTab === true || !servesSelectedBackend() || activeConfig() !== null
      const tab = inTab ? window.open('', '_blank') : null
      mutation.mutate(forUserId, {
        onSuccess: (url) => {
          if (!options.inTab) {
            trackEvent(METRICS.SUBSCRIPTION_CTA_CLICK, { target: forUserId ? 'partner' : 'self' })
          }
          // The portal reports as this same analytics user (see
          // billingAnalyticsFragment); a fragment, so no server sees it.
          const fragment = billingAnalyticsFragment(user?.id, userOption(user, UserOptions.ANALYTICS))
          const target = fragment && !url.includes('#') ? `${url}#${fragment}` : url
          if (tab) {
            tab.opener = null
            tab.location.href = target
          } else if (!inTab) {
            show(target, forUserId)
          } else {
            window.location.assign(target)
          }
          options.onOpened?.()
        },
        onError: (err) => {
          tab?.close()
          toast.error(apiErrorMessage(err))
        },
      })
    },
  }
}
