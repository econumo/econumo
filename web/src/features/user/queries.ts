import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import * as userApi from '@/api/user'
import { UserOptions } from '@/api/dto/user'
import type { CurrentUserDto } from '@/api/dto/user'
import type { Id } from '@/api/types'
import { queryKeys, TEN_MINUTES } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import { readDeletionCleanup, replaceDeletionCleanupIf } from '@/api/client'
import { rememberAnalyticsPreference } from '@/lib/analyticsPreference'
import { getBillingUrl } from '@/lib/config'
import { accessDaysLeft, deriveAccessState, isFutureUtc, isRenewing } from '@/lib/access'
import { toastWriteError } from '@/lib/apiError'
import { fetchUser, writeUser } from './userCache'
import type { AccessState } from '@/lib/access'
import { notAppsDuringRecovery } from '@/features/apps/connectivity'

export function useUserData() {
  const queryClient = useQueryClient()
  return useQuery({ queryKey: queryKeys.user, queryFn: () => fetchUser(queryClient), staleTime: TEN_MINUTES })
}

// The payment portal's view of the subscription, asked only where billing is
// configured. Without an answer (billing off, an older portal, a failure) the
// server reports available: false and the app behaves as it always has.
export function useBillingAccess() {
  return useQuery({
    queryKey: queryKeys.billingAccess,
    queryFn: userApi.getBillingAccess,
    staleTime: 5 * 60_000,
    enabled: getBillingUrl() !== '',
  })
}

export interface AccessStateView {
  state: AccessState | undefined
  accessUntil: string
  // null while renewing: a renewing subscription counts down to nothing
  daysLeft: number | null
  // billing's view: a subscription still billing; renewsAt is its next
  // renewal while that is ahead ('' otherwise); endsAt a scheduled end
  renewing: boolean
  renewsAt: string
  endsAt: string
  // billing answered and the user doesn't pay: their access-until date is a
  // trial's end, not a subscription's (unknown when billing hasn't answered)
  onTrial: boolean
  // false while billing's view is still loading: ending warnings wait for it,
  // or a renewing subscriber would see one flash
  billingSettled: boolean
  billingEnabled: boolean
}

export function useAccessState(): AccessStateView {
  const { data: user } = useUserData()
  const { data: billing, isPending: billingPending, fetchStatus: billingFetch } = useBillingAccess()
  const billingEnabled = getBillingUrl() !== ''
  // offline the query pauses: nothing is coming, so behave as unavailable
  const billingSettled = !billingEnabled || !billingPending || billingFetch === 'paused'
  if (!user) {
    return { state: undefined, accessUntil: '', daysLeft: null, renewing: false, renewsAt: '', endsAt: '', onTrial: false, billingSettled, billingEnabled }
  }
  const state = deriveAccessState(user.accessLevel, user.accessUntil)
  const billingUser = billingEnabled && billing?.available ? billing.user : null
  const renewing = state !== 'readonly' && isRenewing(billingUser)
  return {
    state,
    accessUntil: user.accessUntil,
    daysLeft: state === 'trial' && !renewing ? accessDaysLeft(user.accessUntil) : null,
    renewing,
    renewsAt: renewing && isFutureUtc(billingUser!.renewsAt) ? billingUser!.renewsAt : '',
    endsAt: state !== 'readonly' && !renewing && billingUser?.endsAt ? billingUser.endsAt : '',
    // a failed charge or a scheduled end means a subscription, whatever paid says
    onTrial: state === 'trial' && billingUser !== null && !billingUser.paid && !billingUser.paymentFailed && !billingUser.endsAt,
    billingSettled,
    billingEnabled,
  }
}

// Ids of the connections billing reports as renewing subscribers.
export function useRenewingConnectionIds(): ReadonlySet<string> {
  const { data: billing } = useBillingAccess()
  if (getBillingUrl() === '' || !billing?.available) return new Set()
  return new Set(billing.connections.filter((c) => c.renewing).map((c) => c.id))
}

export function userOption(user: CurrentUserDto | undefined, name: UserOptions): string | null {
  return user?.options.find((o) => o.name === name)?.value ?? null
}

export function userCurrencyId(user: CurrentUserDto | undefined): string | null {
  return userOption(user, UserOptions.CURRENCY_ID)
}

// Vue quirk preserved: an ABSENT onboarding option means completed — only an
// explicit non-'completed' value routes the user into onboarding.
export function isOnboardingCompleted(user: CurrentUserDto | undefined): boolean {
  if (!user) {
    return false
  }
  const option = user.options.find((o) => o.name === UserOptions.ONBOARDING)
  return option === undefined || option.value === 'completed'
}

export function useUpdateName() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: (name: string) => userApi.updateName(name),
    onSuccess: (user) => {
      writeUser(queryClient, user, 'mutation')
      trackEvent(METRICS.USER_UPDATE_NAME)
    },
  })
}

export function useUpdateAvatar() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ icon, color }: { icon: string; color: string }) => userApi.updateAvatar(icon, color),
    onSuccess: (user) => {
      writeUser(queryClient, user, 'mutation')
      // The avatar is denormalized into other payloads (transaction authors,
      // connections, account access), so every cached list may hold the old
      // value — refetch them all; avatar changes are rare enough.
      void queryClient.invalidateQueries({ predicate: notAppsDuringRecovery(queryClient) })
      trackEvent(METRICS.USER_UPDATE_AVATAR)
    },
  })
}

export function useUpdatePassword() {
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ oldPassword, newPassword }: { oldPassword: string; newPassword: string }) =>
      userApi.updatePassword(oldPassword, newPassword),
    onSuccess: () => trackEvent(METRICS.USER_UPDATE_PASSWORD),
  })
}

export function useRequestEmailChange() {
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ newEmail, password }: { newEmail: string; password: string }) =>
      userApi.requestEmailChange(newEmail, password),
  })
}

export function useConfirmEmailChange() {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ code }: { code: string }) => userApi.confirmEmailChange(code),
    onSuccess: (user) => {
      writeUser(queryClient, user, 'mutation')
      trackEvent(METRICS.USER_CHANGE_EMAIL)
    },
  })
}

export function useRequestUserDeletion() {
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ password }: { password: string }) => userApi.requestUserDeletion(password),
    // Here rather than in the page, so it also runs once the page is gone.
    onMutate: () => ({ cleanupFlag: readDeletionCleanup() }),
    // This session answered, so no earlier final request marked the account (a
    // mark revokes it), and the new request row refuses a late one. A newer
    // stamp belongs to a later final request and stays.
    onSuccess: (_data, _vars, sent) => {
      if (sent?.cleanupFlag != null) {
        replaceDeletionCleanupIf(sent.cleanupFlag, null)
      }
    },
  })
}

export function useConfirmUserDeletion() {
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ code, timeout }: { code: string; timeout?: number }) => userApi.confirmUserDeletion(code, { timeout }),
    onSuccess: () => trackEvent(METRICS.USER_DELETE_DATA_CONFIRM_CODE),
  })
}

export function useScheduleUserDeletion() {
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: ({ code, timeout }: { code: string; timeout?: number }) => userApi.scheduleUserDeletion(code, { timeout }),
    onSuccess: () => trackEvent(METRICS.USER_DELETE_DATA),
  })
}

export function useResendEmailChangeCode() {
  return useMutation({
    meta: { handlesOwnErrors: true },
    mutationFn: () => userApi.resendEmailChangeCode(),
  })
}

export function useUpdateCurrency() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ currency, currencyId }: { currency: string; currencyId: string }) => userApi.updateCurrency(currency, currencyId),
    onSuccess: (user) => {
      writeUser(queryClient, user, 'mutation')
      trackEvent(METRICS.USER_UPDATE_CURRENCY)
    },
  })
}

export function useCompleteOnboarding() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (body: { skipHandoff?: boolean } | void) => {
      try {
        return await userApi.completeOnboarding(body ?? {})
      } catch (err) {
        // the refusal's code is not readable here: the user read shows what blocked completion
        await queryClient.cancelQueries({ queryKey: queryKeys.user })
        await queryClient.fetchQuery({ queryKey: queryKeys.user, queryFn: () => fetchUser(queryClient), staleTime: 0 }).catch(() => undefined)
        throw err
      }
    },
    onSuccess: (user) => {
      writeUser(queryClient, user, 'mutation')
      trackEvent(METRICS.USER_COMPLETE_ONBOARDING)
    },
  })
}

export function useUpdateAnalytics() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (enabled: boolean) => {
      // Fired before the write so an opting-out user's last event still lands;
      // opting in is tracked after, once events are allowed again.
      if (!enabled) {
        trackEvent(METRICS.USER_UPDATE_ANALYTICS, { enabled })
      }
      const user = await userApi.updateAnalytics(enabled)
      rememberAnalyticsPreference(enabled)
      if (enabled) {
        trackEvent(METRICS.USER_UPDATE_ANALYTICS, { enabled })
      }
      return user
    },
    onSuccess: (user) => {
      writeUser(queryClient, user, 'mutation')
    },
  })
}

// AI features are on unless the user turned them off (an absent option reads as on).
export function userAiOn(user: CurrentUserDto | undefined): boolean {
  return userOption(user, UserOptions.AI) !== '0'
}

// Whether AI runs for the user now: their option on and full access. A readonly user is treated
// as AI off without changing the stored option, which the Profile switch keeps showing.
export function userAiActive(user: CurrentUserDto | undefined): boolean {
  return user?.accessLevel !== 'readonly' && userAiOn(user)
}

export function useUpdateAi() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (enabled: boolean) => userApi.updateAi(enabled),
    // Only the ai row: a whole user from this write could revert another write in between, such as
    // a suggestion switch.
    onSuccess: (user, enabled) => {
      writeUser(queryClient, withOptionsFrom(queryClient.getQueryData<CurrentUserDto>(queryKeys.user), user, [UserOptions.AI]), 'mutation')
      // the server drops an opted-out user's open suggestions on the next read
      void queryClient.invalidateQueries({ queryKey: queryKeys.importSuggestions })
      trackEvent(METRICS.USER_UPDATE_AI, { enabled })
    },
  })
}

export function useUpdateInactivityPeriod() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (months: number) => userApi.updateInactivityPeriod(months),
    onSuccess: (user, months) => {
      writeUser(queryClient, user, 'mutation')
      trackEvent(METRICS.USER_UPDATE_INACTIVITY_PERIOD, { months })
    },
  })
}

// The import suggestion switches are on unless turned off, like the main AI switch.
export function userAiSuggestRules(user: CurrentUserDto | undefined): boolean {
  return userOption(user, UserOptions.AI_SUGGEST_RULES) !== '0'
}

export function userAiSuggestFill(user: CurrentUserDto | undefined): boolean {
  return userOption(user, UserOptions.AI_SUGGEST_FILL) !== '0'
}

export function userAiSuggestIcons(user: CurrentUserDto | undefined): boolean {
  return userOption(user, UserOptions.AI_SUGGEST_ICONS) !== '0'
}

export function userAiImportFiles(user: CurrentUserDto | undefined): boolean {
  return userOption(user, UserOptions.AI_IMPORT_FILES) !== '0'
}

// Whether AI may read an imported file now (a CSV's first row, or a whole statement after consent): AI active
// for the user and "Analyze import files" on. The server applies the same gate.
export function userAiImportFilesActive(user: CurrentUserDto | undefined): boolean {
  return userAiActive(user) && userAiImportFiles(user)
}

// Whether AI icons may be asked for now: AI active for the user and "Suggest icons" on. The
// server applies the same gate (and needs a decision model, see isAiDecisionsEnabled).
export function userAiIconsActive(user: CurrentUserDto | undefined): boolean {
  return userAiActive(user) && userAiSuggestIcons(user)
}

function withOption(user: CurrentUserDto, name: UserOptions, value: string): CurrentUserDto {
  const options = user.options.some((o) => o.name === name)
    ? user.options.map((o) => (o.name === name ? { ...o, value } : o))
    : [...user.options, { name, value }]
  return { ...user, options }
}

const aiSuggestionOptions = [UserOptions.AI_SUGGEST_RULES, UserOptions.AI_SUGGEST_FILL, UserOptions.AI_SUGGEST_ICONS, UserOptions.AI_IMPORT_FILES]

// The cached user with only the named option rows taken from another copy of the user.
function withOptionsFrom(current: CurrentUserDto | undefined, from: CurrentUserDto, names: UserOptions[]): CurrentUserDto {
  if (!current) return from
  return names.reduce((user, name) => {
    const value = userOption(from, name)
    // absent reads as on, like the row it replaces
    return value === null ? { ...user, options: user.options.filter((o) => o.name !== name) } : withOption(user, name, value)
  }, current)
}

// Only the suggestion switch rows: a whole user from this write could revert another write in
// between, such as the main AI switch.
function withAiSuggestionOptions(current: CurrentUserDto | undefined, from: CurrentUserDto): CurrentUserDto {
  return withOptionsFrom(current, from, aiSuggestionOptions)
}

// A batch of queued switch writes, per query client: the switches as the server last had them (the
// cache before the batch's first change, then each taken write's answer) and the first error of
// the batch, shown once when it settles. Each write's own previous value already carries the
// earlier writes' optimistic changes, so only this can undo one the server never took.
const suggestionBatches = new WeakMap<QueryClient, { server: CurrentUserDto | undefined; error?: { err: unknown } }>()

const updateAiSuggestionsKey = ['user', 'update-ai-suggestions'] as const

type AiSuggestionSwitches = { suggestRules: boolean; suggestFill: boolean; suggestIcons: boolean; importFiles: boolean }

// The full body of each queued write, by its variables: fixed in onMutate (at the click, even for
// a queued write), so it never carries a later click's change, which a refused later write would
// otherwise leave applied.
const suggestionBodies = new WeakMap<Partial<AiSuggestionSwitches>, AiSuggestionSwitches>()

// A switch names only its own change; the other values come from the cached user at the click,
// which already carries every earlier click's optimistic change, never from the caller's props,
// which can lag a render behind. The writes are queued in one scope so the server commits them
// in click order and the latest toggle wins.
function suggestionBody(user: CurrentUserDto | undefined, change: Partial<AiSuggestionSwitches>): AiSuggestionSwitches {
  return {
    suggestRules: change.suggestRules ?? userAiSuggestRules(user),
    suggestFill: change.suggestFill ?? userAiSuggestFill(user),
    suggestIcons: change.suggestIcons ?? userAiSuggestIcons(user),
    importFiles: change.importFiles ?? userAiImportFiles(user),
  }
}

export function useUpdateAiSuggestions() {
  const queryClient = useQueryClient()
  // the mutation calling this still counts itself; a queued one counts too
  const othersPending = () => queryClient.isMutating({ mutationKey: updateAiSuggestionsKey }) > 1
  const settleSuggestionBatch = () => {
    const batch = suggestionBatches.get(queryClient)
    suggestionBatches.delete(queryClient)
    const server = batch?.server
    if (server) writeUser(queryClient, withAiSuggestionOptions(queryClient.getQueryData<CurrentUserDto>(queryKeys.user), server), 'mutation')
    if (batch?.error) {
      void queryClient.invalidateQueries({ queryKey: queryKeys.user })
      toastWriteError(batch.error.err)
    }
  }
  return useMutation({
    mutationKey: updateAiSuggestionsKey,
    scope: { id: 'user-update-ai-suggestions' },
    mutationFn: (change: Partial<AiSuggestionSwitches>) =>
      userApi.updateAiSuggestions(suggestionBodies.get(change) ?? suggestionBody(queryClient.getQueryData<CurrentUserDto>(queryKeys.user), change)),
    onMutate: async (change) => {
      await queryClient.cancelQueries({ queryKey: queryKeys.user })
      const previous = queryClient.getQueryData<CurrentUserDto>(queryKeys.user)
      const body = suggestionBody(previous, change)
      const { suggestRules, suggestFill, suggestIcons, importFiles } = body
      suggestionBodies.set(change, body)
      if (!othersPending() || !suggestionBatches.has(queryClient)) {
        suggestionBatches.set(queryClient, { server: previous })
      }
      if (previous) {
        const switches: [UserOptions, boolean][] = [
          [UserOptions.AI_SUGGEST_RULES, suggestRules],
          [UserOptions.AI_SUGGEST_FILL, suggestFill],
          [UserOptions.AI_SUGGEST_ICONS, suggestIcons],
          [UserOptions.AI_IMPORT_FILES, importFiles],
        ]
        const next = switches.reduce((user, [name, on]) => withOption(user, name, on ? '1' : '0'), previous)
        writeUser(queryClient, next, 'mutation')
      }
    },
    // While a later toggle is queued, the cache keeps the optimistic state; the last write of the
    // batch settles it from what the server took and shows the batch's first error, even when a
    // later write was taken. Having an onError of its own, this write gets no global no-response
    // toast: a refused write must not go unnoticed.
    onError: (err) => {
      const batch = suggestionBatches.get(queryClient)
      if (batch) batch.error ??= { err }
      else toastWriteError(err)
      if (!othersPending()) settleSuggestionBatch()
    },
    onSuccess: (user, change) => {
      const { suggestRules, suggestFill, suggestIcons, importFiles } = suggestionBodies.get(change) ?? suggestionBody(user, change)
      const batch = suggestionBatches.get(queryClient)
      if (batch) batch.server = withAiSuggestionOptions(batch.server, user)
      if (!othersPending()) settleSuggestionBatch()
      void queryClient.invalidateQueries({ queryKey: queryKeys.importSuggestions })
      trackEvent(METRICS.USER_AI_SUGGESTIONS_UPDATE, { rules: suggestRules, fill: suggestFill, icons: suggestIcons, importFiles })
    },
  })
}

export function useUpdateLastSeenVersion() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (version: string) => userApi.updateLastSeenVersion(version),
    onSuccess: (user) => {
      writeUser(queryClient, user, 'mutation')
    },
  })
}

export function useUpdateDefaultBudget() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (budgetId: Id) => userApi.updateDefaultBudget(budgetId),
    onSuccess: (user) => {
      writeUser(queryClient, user, 'mutation')
      void queryClient.invalidateQueries({ queryKey: queryKeys.budget })
      trackEvent(METRICS.USER_UPDATE_DEFAULT_BUDGET)
    },
  })
}
