import type { Query, QueryClient } from '@tanstack/react-query'
import { fetchUser, writeUser } from '@/features/user/userCache'
import { mintIdempotencyKey } from '@/api/client'
import { finishOnboardingImport } from '@/api/onboarding'
import { getSessionUserId } from '@/lib/storage'
import type { CurrentUserDto } from '@/api/dto/user'
import { queryKeys } from '@/app/queryKeys'
import { isAiDecisionsEnabled } from '@/lib/config'
import { userAiActive } from '@/features/user/queries'
import { METRICS, trackEvent } from '@/lib/metrics'
import { classify } from '@/lib/keptKey'
import { emptyDraft, loadDraft, saveDraft, type Day0Step } from './draft'
import { onboardingProgress, storedStepState } from './onboardingProgress'

// when, after a CSV import, finish-import and save-accounts, the lists are refetched to
// show the AI's icons and savings: the icon review starts 15 s after an import's last chunk
// and every job may take up to 90 s
export const AI_REFRESH_DELAYS_MS = [10_000, 30_000, 60_000, 110_000]

export const notUser = (q: Query) => q.queryKey[0] !== queryKeys.user[0]

// Sends a Day 0 step under the key kept in the draft. The key lives until the server answers
// the step: a retry after a lost answer is then answered as a replay, which means the step
// committed. Its answer (the budget, the row mappings) is lost with it, so once a user read
// started after the replay shows the step done, the step is called again under a fresh key:
// a done step writes nothing and answers with the current state and its mappings.
// A finished onboarding counts every step done, as on the server. A read that
// shows another user (another tab signed in meanwhile) settles nothing, and
// nothing is sent under that session: the step would run on the signed-in
// user's row with this user's draft. A session whose user is not known yet
// (signed in before it was kept) is let through.
export class StepSessionChangedError extends Error {
  constructor() {
    super('The session belongs to another user')
  }
}

function sendAs<T>(userId: string, call: (key: string) => Promise<T>, key: string): Promise<T> {
  const sessionUser = getSessionUserId()
  if (sessionUser !== null && sessionUser !== userId) return Promise.reject(new StepSessionChangedError())
  return call(key)
}

export async function sendStep<T>(queryClient: QueryClient, userId: string, step: Day0Step, call: (key: string) => Promise<T>): Promise<T> {
  const keyed = loadDraft(userId) ?? emptyDraft()
  const key = (keyed.keys[step] ??= mintIdempotencyKey())
  saveDraft(userId, keyed)
  try {
    return await sendAs(userId, call, key)
  } catch (err) {
    if (classify(err) !== 'replay') throw err
    // a refetch of the user started before the replay may predate the commit
    await queryClient.cancelQueries({ queryKey: queryKeys.user })
    const user = await queryClient.fetchQuery({ queryKey: queryKeys.user, queryFn: () => fetchUser(queryClient), staleTime: 0 })
    if (user.id !== userId) throw err
    const progress = onboardingProgress(user)
    if (progress !== null && storedStepState(progress, step) !== 'done') throw err
    const fresh = loadDraft(userId) ?? emptyDraft()
    fresh.keys[step] = mintIdempotencyKey()
    saveDraft(userId, fresh)
    return await sendAs(userId, call, fresh.keys[step])
  }
}

let aiRefresh: ReturnType<typeof setTimeout>[] = []

export function cancelAiRefresh(): void {
  aiRefresh.forEach(clearTimeout)
  aiRefresh = []
}

// Module-level, not tied to a component: the import may come from the Settings data page, and
// finishing onboarding meanwhile must not stop the icons from showing up. Without AI (or with
// the user's AI option off or readonly access) there is nothing to wait for; a logout or another user signing in (a
// different cached user) ends it.
export function scheduleAiRefresh(queryClient: QueryClient): void {
  cancelAiRefresh()
  const user = queryClient.getQueryData<CurrentUserDto>(queryKeys.user)
  if (!isAiDecisionsEnabled() || !user || !userAiActive(user)) return
  const userId = user.id
  aiRefresh = AI_REFRESH_DELAYS_MS.map((delay) =>
    setTimeout(() => {
      if (queryClient.getQueryData<CurrentUserDto>(queryKeys.user)?.id !== userId) {
        cancelAiRefresh()
        return
      }
      for (const queryKey of [queryKeys.categories, queryKeys.accounts, queryKeys.budgets, queryKeys.budget, queryKeys.budgetPlan]) {
        void queryClient.invalidateQueries({ queryKey })
      }
    }, delay),
  )
}

let inFlight: Promise<boolean> | null = null

// The one path that settles the import step while onboarding is in progress: the server marks
// `import`, creates the budget when there is none and starts the AI savings job. The client never
// writes `import` through update-onboarding. Resolves false when there was nothing to settle
// (onboarding over, or the step already done); concurrent callers share one request, and the
// key lives in the Day 0 draft so a retry after a lost answer is answered as a replay.
export function finishImportStep(queryClient: QueryClient): Promise<boolean> {
  inFlight ??= run(queryClient).finally(() => {
    inFlight = null
  })
  return inFlight
}

async function run(queryClient: QueryClient): Promise<boolean> {
  const user = queryClient.getQueryData<CurrentUserDto>(queryKeys.user)
  const option = onboardingProgress(user)
  if (!user || option === null || storedStepState(option, 'import') === 'done') return false
  let result
  try {
    result = await sendStep(queryClient, user.id, 'import', (key) => finishOnboardingImport({ idempotencyKey: key }))
  } catch (err) {
    // the step may have committed with its answer lost: the refetched user shows it done
    void queryClient.invalidateQueries()
    throw err
  }
  await queryClient.cancelQueries({ queryKey: queryKeys.user })
  writeUser(queryClient, result.user, 'mutation')
  const done = loadDraft(user.id) ?? emptyDraft()
  done.budgetId = result.budgetId || done.budgetId
  delete done.keys.import
  saveDraft(user.id, done)
  void queryClient.invalidateQueries({ predicate: notUser })
  trackEvent(METRICS.ONBOARDING_IMPORT_FINISHED, { budget: result.budgetId !== '' })
  scheduleAiRefresh(queryClient)
  return true
}
