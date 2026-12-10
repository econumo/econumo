import type { QueryClient } from '@tanstack/react-query'
import { writeUser } from '@/features/user/userCache'
import { UserOptions, type CurrentUserDto } from '@/api/dto/user'
import { updateOnboarding } from '@/api/user'
import { queryKeys } from '@/app/queryKeys'
import { isOnboardingCompleted, userOption } from '@/features/user/queries'

export type OnboardingStepKey = 'import' | 'categories' | 'accounts' | 'plan' | 'home_screen' | 'connect'
// the steps whose state lives in the onboarding option; add to home screen is per device
export type StoredStepKey = Exclude<OnboardingStepKey, 'home_screen'> | 'notifications'
// The notifications entry is written only by its own onboarding routes, never by update-onboarding.
export type GenericStepKey = Exclude<StoredStepKey, 'notifications'>

const HANDOFF_MARKER = '~notifications'

export type OnboardingStepState = 'open' | 'done' | 'skipped'
type Answer = Exclude<OnboardingStepState, 'open'>

export function storedStepState(option: string | null, key: StoredStepKey): OnboardingStepState {
  const keys = (option ?? '').split(',')
  if (keys.includes(key)) return 'done'
  if (keys.includes(`!${key}`)) return 'skipped'
  // Connect replaced the Apple Wallet step; an answer given to that step still counts.
  if (key === 'connect') {
    if (keys.includes('apple_wallet')) return 'done'
    if (keys.includes('!apple_wallet')) return 'skipped'
  }
  return 'open'
}

// The install hand-off to the installed app is under way; it only blocks automatic completion.
export function handoffPending(option: string | null): boolean {
  return (option ?? '').split(',').includes(HANDOFF_MARKER)
}

// The server refuses a key listed twice, so a new state replaces the old one.
export function withStepState(option: string | null, key: StoredStepKey, state: Answer): string {
  const rest = (option ?? '').split(',').filter((k) => k !== '' && k !== key && k !== `!${key}`)
  return [...rest, state === 'done' ? key : `!${key}`].join(',')
}

const ONBOARDING_STARTED = 'started'

const NOTIFICATIONS_ENTRIES = new Set(['notifications', '!notifications', HANDOFF_MARKER])

// The server keeps its stored notifications entry whatever update-onboarding sends, and a stale
// tab sending one could only race the step's own routes, so the body never carries it.
export function withoutNotificationsEntry(value: string): string {
  const rest = value.split(',').filter((k) => k !== '' && !NOTIFICATIONS_ENTRIES.has(k))
  return rest.length === 0 ? ONBOARDING_STARTED : rest.join(',')
}

// While onboarding is in progress the onboarding option holds "started"
// (nothing answered) or the answered step list; "completed" (or an absent
// option, a user predating onboarding) is terminal: null, nothing is written.
export function onboardingProgress(user: CurrentUserDto | undefined): string | null {
  if (user === undefined || isOnboardingCompleted(user)) return null
  const value = userOption(user, UserOptions.ONBOARDING)
  return value === null || value === ONBOARDING_STARTED ? '' : value
}

let writesInFlight = 0

// The value is written into the cached user before the request, so two quick
// answers build on each other instead of the second overwriting the first. A
// user fetch already running would put the old value back, so it is cancelled
// first; one started meanwhile (a CSV import refetches everything) is settled
// by refetching once the last write lands, which also cancels it. Only the
// last write reconciles, so overlapping writes do not flicker.
// `import` done is only ever written by finish-import (it creates the budget and starts the AI
// review); the client never pre-marks it, or the server would find it done and do nothing.
export async function writeStepState(queryClient: QueryClient, key: GenericStepKey, state: Answer): Promise<void> {
  if ((key as StoredStepKey) === 'notifications') return
  if (key === 'import' && state === 'done') return
  await queryClient.cancelQueries({ queryKey: queryKeys.user })
  const user = queryClient.getQueryData<CurrentUserDto>(queryKeys.user)
  const option = onboardingProgress(user)
  if (!user || option === null || storedStepState(option, key) === state) return
  const value = withStepState(option, key, state)
  writeUser(queryClient, { ...user, options: user.options.map((o) => (o.name === UserOptions.ONBOARDING ? { ...o, value } : o)) }, 'mutation')
  writesInFlight++
  try {
    const saved = await updateOnboarding(withoutNotificationsEntry(value))
    if (writesInFlight === 1) writeUser(queryClient, saved, 'mutation')
  } catch {
    // the refetch below restores the stored value
  } finally {
    writesInFlight--
    if (writesInFlight === 0) void queryClient.invalidateQueries({ queryKey: queryKeys.user })
  }
}

// Callable from the budget mutations without a hook of their own: nothing is
// sent outside the flow or once the step has an answer.
export function markOnboardingStepDone(queryClient: QueryClient, key: Exclude<GenericStepKey, 'import'>): void {
  if ((key as StoredStepKey) === 'notifications') return
  const option = onboardingProgress(queryClient.getQueryData<CurrentUserDto>(queryKeys.user))
  if (option === null || storedStepState(option, key) !== 'open') return
  void writeStepState(queryClient, key, 'done')
}
