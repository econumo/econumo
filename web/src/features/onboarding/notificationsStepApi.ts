import type { QueryClient } from '@tanstack/react-query'
import { mintIdempotencyKey } from '@/api/client'
import type { CurrentUserDto } from '@/api/dto/user'
import { setOnboardingNotificationsStep, turnOnOnboardingReminder, type TurnOnReminderResult } from '@/api/onboarding'
import { queryKeys } from '@/app/queryKeys'
import { fetchUser, writeUser } from '@/features/user/userCache'
import { classify } from '@/lib/keptKey'
import { METRICS, trackEvent } from '@/lib/metrics'
import { getSessionUserId } from '@/lib/storage'
import { emptyDraft, loadDraft, saveDraft, type NotificationsOp } from './draft'
import { StepSessionChangedError } from './finishImport'
import { onboardingProgress } from './onboardingProgress'

type Entry = '' | 'notifications' | '!notifications' | '~notifications'

function notificationsEntry(option: string): Entry {
  const keys = option.split(',')
  for (const entry of ['notifications', '!notifications', '~notifications'] as const) {
    if (keys.includes(entry)) return entry
  }
  return ''
}

// What each write leaves behind, as the server's own no-op rules read it: an operation whose
// postcondition the stored entry already meets would write nothing if sent again.
const SETTLED: Record<NotificationsOp, (entry: Entry) => boolean> = {
  handoff: (entry) => entry !== '',
  skipped: (entry) => entry === '!notifications' || entry === 'notifications',
  done: (entry) => entry === 'notifications',
  turnOn: (entry) => entry === 'notifications' || entry === '!notifications',
}

function keyFor(userId: string, op: NotificationsOp): string {
  const draft = loadDraft(userId) ?? emptyDraft()
  const keys = (draft.notificationKeys ??= {})
  const key = (keys[op] ??= mintIdempotencyKey())
  saveDraft(userId, draft)
  return key
}

function dropKey(userId: string, op: NotificationsOp, key: string): void {
  const draft = loadDraft(userId)
  if (draft?.notificationKeys?.[op] !== key) return
  delete draft.notificationKeys[op]
  saveDraft(userId, draft)
}

function sendAs<T>(userId: string, call: (key: string) => Promise<T>, key: string): Promise<T> {
  const sessionUser = getSessionUserId()
  if (sessionUser !== null && sessionUser !== userId) return Promise.reject(new StepSessionChangedError())
  return call(key)
}

async function cachedUser(queryClient: QueryClient): Promise<CurrentUserDto> {
  return queryClient.getQueryData<CurrentUserDto>(queryKeys.user)
    ?? queryClient.fetchQuery({ queryKey: queryKeys.user, queryFn: () => fetchUser(queryClient), staleTime: 0 })
}

// The key is kept until the server answers, so a retry after a lost answer reads as a replay.
// A replay has used the key up: the user read then tells whether this operation's postcondition
// holds; when it does not (a replay of a write still in flight, or one the server answered as a
// no-op), the operation is sent once more under a fresh key and the server answers the current state.
async function send<T>(
  queryClient: QueryClient,
  op: NotificationsOp,
  call: (key: string) => Promise<T>,
  fromUser: (user: CurrentUserDto) => T,
): Promise<T> {
  const userId = (await cachedUser(queryClient)).id
  const key = keyFor(userId, op)
  try {
    const result = await sendAs(userId, call, key)
    dropKey(userId, op, key)
    return result
  } catch (err) {
    const outcome = classify(err)
    if (outcome === 'refused') dropKey(userId, op, key)
    if (outcome !== 'replay') throw err
    dropKey(userId, op, key)
    await queryClient.cancelQueries({ queryKey: queryKeys.user })
    const user = await queryClient.fetchQuery({ queryKey: queryKeys.user, queryFn: () => fetchUser(queryClient), staleTime: 0 })
    if (user.id !== userId) throw err
    const progress = onboardingProgress(user)
    if (progress === null || SETTLED[op](notificationsEntry(progress))) return fromUser(user)
    const fresh = keyFor(userId, op)
    const result = await sendAs(userId, call, fresh)
    dropKey(userId, op, fresh)
    return result
  }
}

async function adopt(queryClient: QueryClient, user: CurrentUserDto): Promise<void> {
  await queryClient.cancelQueries({ queryKey: queryKeys.user })
  writeUser(queryClient, user, 'mutation')
}

async function setStep(queryClient: QueryClient, op: Exclude<NotificationsOp, 'turnOn'>): Promise<CurrentUserDto> {
  const user = await send(queryClient, op, (key) => setOnboardingNotificationsStep(op, { idempotencyKey: key }), (u) => u)
  await adopt(queryClient, user)
  return user
}

// Resolves with the user: the marker is pending only when handoffPending() reads it there, since an
// answered step keeps its answer.
export function writeHandoff(queryClient: QueryClient): Promise<CurrentUserDto> {
  return setStep(queryClient, 'handoff')
}

export function skipNotifications(queryClient: QueryClient): Promise<CurrentUserDto> {
  return setStep(queryClient, 'skipped')
}

// The step done without touching the reminder setting: this phone enrolled while the reminder was on.
export function markNotificationsDone(queryClient: QueryClient): Promise<CurrentUserDto> {
  return setStep(queryClient, 'done')
}

// Only the explicit "Turn on daily reminder" tap calls this. A replay settled from the user read
// reports turnedOn false: whether that earlier call switched the reminder is not known.
export async function turnOnReminderStep(queryClient: QueryClient): Promise<TurnOnReminderResult> {
  const result = await send(
    queryClient,
    'turnOn',
    (key) => turnOnOnboardingReminder({ idempotencyKey: key }),
    (user): TurnOnReminderResult => ({ user, turnedOn: false }),
  )
  await adopt(queryClient, result.user)
  void queryClient.invalidateQueries({ queryKey: queryKeys.notificationSettings })
  void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
  if (result.turnedOn) trackEvent(METRICS.NOTIFICATION_REMINDER_ON, { source: 'onboarding' })
  return result
}
