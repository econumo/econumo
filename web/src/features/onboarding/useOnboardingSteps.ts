import { useCallback, useMemo, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import type { AppDto } from '@/api/dto/apps'
import { useAppList } from '@/features/apps/queries'
import { useOfferedBanks } from '@/features/imports/bridge/useOfferedBanks'
import { useImportSources } from '@/features/imports/queries'
import { useUserData } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import { METRICS, trackEvent } from '@/lib/metrics'
import { appsAvailable, isAppleWalletImportEnabled, isDesktop, mcpUrl } from '@/lib/config'
import { isIPhone, isMac, isPhone } from '@/lib/platform'
import { handoffPending, onboardingProgress, storedStepState, writeStepState, type OnboardingStepKey, type OnboardingStepState } from './onboardingProgress'
import { useNotificationsStep } from './useNotificationsStep'

export type { OnboardingStepKey, OnboardingStepState } from './onboardingProgress'

export interface OnboardingStep {
  key: OnboardingStepKey
  state: OnboardingStepState
}

export interface OnboardingSteps {
  steps: OnboardingStep[]
  current: OnboardingStepKey | null
  // false while the install hand-off is pending, even with every listed step answered
  allResolved: boolean
  handoffPending: boolean
  markDone: (key: OnboardingStepKey) => Promise<void>
  skip: (key: OnboardingStepKey) => Promise<void>
  ready: boolean
}

// A done step is read-only. A skipped Notifications step is too: the server keeps a skip against a
// later turn-on (a stale tab must not undo it), so reopening it could only end in a silent no-op;
// the reminder is turned on from Settings instead.
export function isStepLocked(step: OnboardingStep): boolean {
  return step.state === 'done' || (step.key === 'notifications' && step.state === 'skipped')
}

export type ConnectOption = 'apple_wallet' | 'bank' | 'mcp'

// What the Connect step offers on this device and server; with none it is left out.
export function connectOptions(hasBanks: boolean): ConnectOption[] {
  return [
    ...(isAppleWalletImportEnabled() && (isIPhone() || isMac()) ? ['apple_wallet' as const] : []),
    // the browser encrypts the connection, which needs a secure page
    ...(hasBanks && window.isSecureContext ? ['bank' as const] : []),
    ...(mcpUrl() !== '' || isDesktop() ? ['mcp' as const] : []),
  ]
}

// The official apps the Apps step offers: those the user has not installed and
// that may open on this server. One installed by the operator (app:install) is
// installed already.
export function offeredApps(apps: AppDto[] | undefined): AppDto[] {
  return (apps ?? []).filter((app) => app.isGlobal && !app.isInstalled && app.notForServer !== true)
}

export function useOnboardingSteps(): OnboardingSteps {
  const queryClient = useQueryClient()
  const { data: user } = useUserData()
  const sources = useImportSources()
  const notifications = useNotificationsStep().status

  const apps = useAppList()
  const banks = useOfferedBanks()
  const connectNow = connectOptions(banks.names.length > 0).length > 0

  const option = onboardingProgress(user)
  const handoff = handoffPending(option)
  const hasSource = (sources.data ?? []).length > 0
  const online = useOnline()
  // A list restored from the persisted cache is stale until the server answers this visit; offline,
  // or once a fetch failed, no answer is waited for.
  const appsAnswered = !appsAvailable() || !online || apps.failureCount > 0 || apps.isAnsweredAfterMount
  // An answer stored on another visit lists the step only while the server offers apps at all and
  // the list loaded: a failed list leaves the step out, answered or not.
  const appsNow = appsAvailable() && apps.data !== undefined && apps.failureCount === 0
    && (offeredApps(apps.data).length > 0 || storedStepState(option, 'apps') !== 'open')
  // Once the notifications check has settled, a Try again on the step reads afresh: the page must
  // not blank out under it, so only the first check is waited for.
  const [notificationsSettled, setNotificationsSettled] = useState(false)
  if (!notificationsSettled && notifications !== 'pending') setNotificationsSettled(true)
  const [appsSettled, setAppsSettled] = useState<boolean | null>(null)
  // A failed source list only loses the automatic Connect tick, so its retries are not waited for.
  // The app list is disabled without apps on the server and paused offline: only this visit's
  // first answer is waited for, and a failed one only leaves the step out. A later request, which
  // may wait long for its answer or its turn, must not blank the page again.
  const ready = user !== undefined && (!sources.isPending || sources.failureCount > 0) && (notificationsSettled || notifications !== 'pending')
    && (appsSettled !== null || (appsAnswered && (connectOptions(false).length > 0 || !banks.pending)))
  // Settled for the visit once the page is ready: installing the last offered app must not take the
  // step away under the user's tap, and a list that loads late must not push it in ahead of the
  // step the user is on.
  if (appsSettled === null && ready) setAppsSettled(appsNow)
  const showApps = appsSettled ?? appsNow
  // like the apps: banks that load late must not add a step to a guide that was about to end
  const [connectSettled, setConnectSettled] = useState<boolean | null>(null)
  if (connectSettled === null && ready) setConnectSettled(connectNow)
  const showConnect = connectSettled ?? connectNow
  // the phone check comes first: no stored entry lists the step on a desktop
  const showNotifications = isPhone() && !isDesktop() && notifications !== 'hidden'

  const steps = useMemo(() => {
    const keys: OnboardingStepKey[] = [
      'categories',
      'accounts',
      'plan',
      ...(showApps ? ['apps' as const] : []),
      ...(showNotifications ? ['notifications' as const] : []),
      ...(showConnect ? ['connect' as const] : []),
    ]
    return keys.map((key): OnboardingStep => {
      if (key === 'connect' && hasSource) return { key, state: 'done' }
      return { key, state: storedStepState(option, key) }
    })
  }, [option, hasSource, showApps, showNotifications, showConnect])

  const current = steps.find((s) => s.state === 'open')?.key ?? null

  const answer = useCallback(
    async (key: OnboardingStepKey, state: 'done' | 'skipped') => {
      const was = steps.find((s) => s.key === key)?.state
      // Skip on a revisited done step only moves on: the work stays done
      if (was === state || (was === 'done' && state === 'skipped')) return
      trackEvent(state === 'done' ? METRICS.ONBOARDING_STEP_DONE : METRICS.ONBOARDING_STEP_SKIP, { step: key })
      // the step's own routes wrote its answer before it reported one
      if (key === 'notifications') return
      await writeStepState(queryClient, key, state)
    },
    [queryClient, steps],
  )
  const markDone = useCallback((key: OnboardingStepKey) => answer(key, 'done'), [answer])
  const skip = useCallback((key: OnboardingStepKey) => answer(key, 'skipped'), [answer])

  return { steps, current, allResolved: ready && current === null && !handoff, handoffPending: handoff, markDone, skip, ready }
}
