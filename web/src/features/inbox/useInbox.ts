import { useEffect, useReducer } from 'react'
import { isAxiosError } from 'axios'
import { useMemo } from 'react'
import type { AccountDto } from '@/api/dto/account'
import type { ConnectionDto } from '@/api/dto/connection'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import type { ImportFailedEventDto, ImportQueuedEventDto, ImportSourceDto, ImportSuggestionDto } from '@/api/dto/imports'
import type { AppNotificationDto, AppNotificationListDto, NotificationListDto, NotificationReminderCardDto } from '@/api/dto/notification'
import type { RecurringDto } from '@/api/dto/recurring'
import type { Id } from '@/api/types'
import { useAccounts, useFolders } from '@/features/accounts/queries'
import { isUsableNow, NO_APP_NOTIFICATIONS, useAppNotificationList } from '@/features/apps/queries'
import { usePendingInvites, type PendingInvite } from '@/features/connections/pendingInvites'
import { useConnections } from '@/features/connections/queries'
import { canWriteToAccount } from '@/features/connections/shared'
import { isPullProvider } from '@/features/imports/providers'
import { useImportQueue, useImportSources, useImportSuggestions } from '@/features/imports/queries'
import { useNotificationList } from '@/features/notifications/queries'
import { useActiveRecurring } from '@/features/recurring/queries'
import { useFailedWrites, usePendingOps, useStoredQueueSettled } from '@/features/pendingWrites/hooks'
import type { PendingOp } from '@/features/pendingWrites/types'
import { hiddenFolderAccountIds } from '@/features/transactions/useTransactionForm'
import { userAiActive, userAiSuggestRules, useUserData } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import { appsAvailable } from '@/lib/config'
import { isFuture, parseUtcDateTime } from '@/lib/datetime'
import { hasToken } from '@/lib/storage'

export interface Inbox {
  /** changes made on this device that the server refused */
  failedWrites: PendingOp[]
  /** upcoming payments an account won't cover, as the server lists them, with the format its push text uses */
  lowBalance: NotificationListDto
  /** today's "anything to log?" card: until its expiry, and not while an add waits to be sent */
  reminder: NotificationReminderCardDto | null
  /** templates due today or earlier on an account I can post to, oldest first */
  dueRecurring: RecurringDto[]
  invites: PendingInvite[]
  /** connected users marked for deletion; never counted: nothing to act on, and it can stay for weeks */
  markedConnections: ConnectionDto[]
  syncProblems: ImportSourceDto[]
  failed: ImportFailedEventDto[]
  queued: ImportQueuedEventDto[]
  skipped: ImportQueuedEventDto[]
  /** rules the server proposes for imported transactions; none for a readonly user (who can neither accept nor dismiss them), one who opted out of AI or turned rule suggestions off */
  suggestions: ImportSuggestionDto[]
  /** notices of approved apps, only from this mount's live answer while online, never from memory; empty otherwise */
  appNotifications: AppNotificationListDto
  /** failedWrites + lowBalance + reminder + dueRecurring + invites + syncProblems + failed + queued + suggestions + appNotifications; skipped is never counted */
  count: number
  /** the app notice list cannot add a row now: apps are off, no one is signed in, offline, the list failed, or this mount's answer arrived; gates only "All caught up", never isLoaded */
  appsSettled: boolean
  /** the changes stored on this device, the import queue, sources, low balance warnings, recurring AND connections have each resolved (success or error) at least once (no "All caught up" flash) */
  isLoaded: boolean
  /** the import queue, the source list, a suggestion list or the low balance list request failed; any of those sections may be showing stale/partial data */
  importsError: boolean
  // offline with the import queue, sources, suggestions or low balance warnings never loaded on this device
  importsOffline: boolean
  retryImports: () => void
}

export function isSyncProblem(source: ImportSourceDto): boolean {
  // Only a pull provider syncs. A push provider (Apple Wallet) never does —
  // its only "run" is a card remap that leaves a leftover tap queued (e.g. no
  // stored exchange rate) and marks itself "partial"; that tap already
  // surfaces under To review, and the Apple Wallet page has no sync action to
  // retry.
  if (!isPullProvider(source.provider)) return false
  return source.lastRunStatus === 'failed' || source.lastRunStatus === 'partial'
}

// A partner's template on a joint account shows for both of us — either can
// post it, and it leaves both inboxes once one does. Read-only shares are left
// out: their preview has nothing to act on.
export function isDueRecurring(rt: RecurringDto, accounts: AccountDto[] | undefined, meId: Id | undefined): boolean {
  if (isFuture(rt.nextPaymentAt)) return false
  const account = accounts?.find((a) => a.id === rt.accountId)
  return !!account && canWriteToAccount(account, meId)
}

// truthiness, not !== '': a list cached from (or served by) a build without the field must not mark everyone
export function isMarkedForDeletion(connection: ConnectionDto): boolean {
  return !!connection.deletionMarkedAt
}

function isNotFound(query: { isError: boolean; error: unknown }): boolean {
  return query.isError && isAxiosError(query.error) && query.error.response?.status === 404
}

export function hasAppFacts(list: AppNotificationListDto, item: AppNotificationDto): boolean {
  return Object.hasOwn(list.apps, item.appId)
}

// Unlike the lists above, app notices are never shown from memory: a kept
// list may name notices the app has since withdrawn.
function useLiveAppNotifications(query: ReturnType<typeof useAppNotificationList>, online: boolean): AppNotificationListDto {
  const list = query.data
  const usable = list !== undefined && isUsableNow(query, online)
  return useMemo(
    () => (list === undefined || !usable ? NO_APP_NOTIFICATIONS : { ...list, items: list.items.filter((item) => hasAppFacts(list, item)) }),
    [list, usable],
  )
}

export function formatInboxCount(count: number): string {
  return count > 99 ? '99+' : String(count)
}

const NO_WARNINGS: NotificationListDto = { items: [], reminder: null, numberFormat: null }

// The server hides an expired card only on a read, and offline (or in a background tab) none comes.
function useVisibleReminder(card: NotificationReminderCardDto | null | undefined): NotificationReminderCardDto | null {
  const [, recheck] = useReducer((n: number) => n + 1, 0)
  const expiresAt = card ? parseUtcDateTime(card.expiresAt).getTime() : null
  useEffect(() => {
    if (expiresAt === null) return
    const timer = setTimeout(recheck, Math.max(0, expiresAt - Date.now()))
    const onVisible = () => { if (document.visibilityState === 'visible') recheck() }
    document.addEventListener('visibilitychange', onVisible)
    return () => {
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', onVisible)
    }
  }, [expiresAt])
  const addWaits = usePendingOps().some((op) => op.kind === 'tx-create' && op.status === 'waiting')
  return card && expiresAt !== null && Date.now() < expiresAt && !addWaits ? card : null
}

export function useInbox(): Inbox {
  const failedWrites = useFailedWrites()
  const storedQueueSettled = useStoredQueueSettled()
  const { invites } = usePendingInvites()
  const connections = useConnections()
  const markedConnections = (connections.data ?? []).filter(isMarkedForDeletion)
  const queue = useImportQueue()
  const sources = useImportSources()
  const suggestionList = useImportSuggestions()
  const { data: user } = useUserData()
  // a readonly user cannot act on suggestions, and one who opted out of AI or turned them off
  // gets none of it; either way that list is shown empty, so it never decides the offline notice
  const noRuleSuggestions = !userAiActive(user) || !userAiSuggestRules(user)
  const notificationList = useNotificationList()
  // an older server without the route has no warnings to list
  const notificationsGone = isNotFound(notificationList)
  const importsOffline = useUnavailableOffline(queue, sources, ...(noRuleSuggestions ? [] : [suggestionList]), ...(notificationsGone ? [] : [notificationList]))
  const recurring = useActiveRecurring()
  const { data: accounts } = useAccounts()
  const folders = useFolders()
  const foldersKnown = folders.data !== undefined || folders.isError
  // a hidden folder's accounts are out of the way on purpose, so they don't ask for attention
  const hiddenAccountIds = hiddenFolderAccountIds(accounts ?? [], folders.data ?? [])
  // useActiveRecurring already sorts by next payment, so the oldest debt leads
  const dueRecurring = foldersKnown
    ? (recurring.data ?? []).filter((rt) => !hiddenAccountIds.has(rt.accountId) && isDueRecurring(rt, accounts, user?.id))
    : []
  const syncProblems = (sources.data ?? []).filter(isSyncProblem)
  const queued = queue.data?.queued ?? []
  const skipped = queue.data?.skipped ?? []
  const failed = queue.data?.failed ?? []
  // a 404 is an older server without the route: there is nothing to suggest (a list cached or
  // restored from before shows nothing either), not a failure
  const suggestionsGone = isNotFound(suggestionList)
  const suggestions = noRuleSuggestions || suggestionsGone ? [] : (suggestionList.data ?? [])
  const suggestionsError = !noRuleSuggestions && suggestionList.isError && !suggestionsGone
  const lowBalance: NotificationListDto = notificationsGone || !notificationList.data ? NO_WARNINGS : notificationList.data
  const notificationsError = notificationList.isError && !notificationsGone
  const appNotificationList = useAppNotificationList()
  const online = useOnline()
  const appNotifications = useLiveAppNotifications(appNotificationList, online)
  const appsSettled =
    !appsAvailable() || !hasToken() || !online || appNotificationList.status === 'error' || appNotificationList.isAnsweredAfterMount
  const reminder = useVisibleReminder(lowBalance.reminder)
  return {
    failedWrites,
    lowBalance,
    reminder,
    dueRecurring,
    invites,
    markedConnections,
    syncProblems,
    failed,
    queued,
    skipped,
    suggestions,
    appNotifications,
    appsSettled,
    count: failedWrites.length + lowBalance.items.length + (reminder ? 1 : 0) + dueRecurring.length + invites.length + syncProblems.length + failed.length + queued.length + suggestions.length + appNotifications.items.length,
    isLoaded:
      storedQueueSettled &&
      (queue.data !== undefined || queue.isError) &&
      (noRuleSuggestions || suggestionList.data !== undefined || suggestionList.isError) &&
      (sources.data !== undefined || sources.isError) &&
      (notificationList.data !== undefined || notificationList.isError) &&
      (recurring.data !== undefined || recurring.isError) &&
      (connections.data !== undefined || connections.isError) &&
      foldersKnown,
    importsError: !importsOffline && (queue.isError || sources.isError || suggestionsError || notificationsError),
    importsOffline,
    retryImports: () => {
      void queue.refetch()
      void sources.refetch()
      void notificationList.refetch()
      if (!noRuleSuggestions) void suggestionList.refetch()
    },
  }
}
