import { queryClient } from '@/app/queryClient'
import { endAppsSession } from '@/features/apps/session'
import { endAuditSession } from '@/features/audit/session'
import { forgetBankConnections } from '@/features/imports/bridge/forget'
import { clearPendingWrites } from '@/features/pendingWrites/store'
import { resetAnalyticsIdentity } from '@/lib/analytics'
import { clearPersistedQueryCache } from '@/lib/queryPersist'
import { noNewSession, retireSession, type RetiredSession } from '@/lib/retiredSession'
import { clearSignedOutStorage } from '@/lib/signOutStorage'
import { clearConfig } from '@/features/appLock/config'
import { clearAddTransactionLink } from '@/features/authserver/postLoginRedirect'
import { clearAllDrafts } from '@/features/onboarding/draft'

// `retired`: the session its caller already retired (null: there was none);
// left out, this retires the current one itself.
export async function signOutLocally(opts?: { keepPendingWrites?: boolean; keepAppLock?: boolean; retired?: RetiredSession | null }): Promise<void> {
  const retired = opts?.retired === undefined ? retireSession() : opts.retired
  // A sign-out without a session has no identity left to end: the sign-out or
  // the 401 that removed the token already reset it.
  if (retired) {
    resetAnalyticsIdentity({ onlyIf: noNewSession })
  }
  endAppsSession(queryClient)
  endAuditSession(queryClient)
  // A session stored since the retirement (another tab's sign-in during the
  // caller's requests) owns what is stored now.
  if (!noNewSession()) {
    return
  }
  clearAddTransactionLink()
  // onboarding progress typed on this browser is never left for whoever signs in next
  clearAllDrafts()
  if (!opts?.keepAppLock) {
    clearConfig()
  }
  // before this function's awaits: a sign-in finished meanwhile in another tab writes keys this must not take
  clearSignedOutStorage()
  await Promise.all([
    clearPersistedQueryCache({ stillRetired: noNewSession }),
    forgetBankConnections(noNewSession),
    opts?.keepPendingWrites ? undefined : clearPendingWrites(noNewSession),
  ])
}
