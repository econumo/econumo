import { useCallback, useState } from 'react'
import { writeUser } from '@/features/user/userCache'
import { useQueryClient } from '@tanstack/react-query'
import type { CurrentUserDto } from '@/api/dto/user'
import {
  saveOnboardingAccounts,
  saveOnboardingCategories,
  saveOnboardingPlan,
  type AccountBalanceChange,
  type AccountCurrencyChange,
  type IconChange,
} from '@/api/onboarding'
import type { Id } from '@/api/types'
import { queryKeys } from '@/app/queryKeys'
import { useAccounts } from '@/features/accounts/queries'
import { useUserData } from '@/features/user/queries'
import { scheduleIconRefresh } from '@/features/iconSuggestion/refresh'
import { placeholderIcon } from '@/lib/icons'
import { METRICS, trackEvent } from '@/lib/metrics'
import { getSessionUserId, hasToken } from '@/lib/storage'
import { notUser, sendStep, StepSessionChangedError } from './finishImport'
import { onboardingProgress, storedStepState } from './onboardingProgress'
import {
  emptyDraft,
  loadDraft,
  saveDraft,
  isDraftFinished,
  saveForm as storeForm,
  type AccountRow,
  type CategoryRow,
  type Day0Draft,
  type Day0Forms,
  type Day0Step,
} from './draft'
import { notAppsDuringRecovery } from '@/features/apps/connectivity'

export type CategoryReview = { archive: Id[]; restore: Id[]; icons?: IconChange[] }
export type AccountReview = {
  hide: Id[]
  unhide: Id[]
  currencies?: AccountCurrencyChange[]
  balances?: AccountBalanceChange[]
  icons?: IconChange[]
}

// The user query is answered by the step itself, so it is never refetched over that answer (notUser).

// Each step is one server call that writes everything and marks the step done.
// The client only keeps the submitted form and the step's Idempotency-Key in the
// draft (see sendStep): a response lost on the way back never writes twice.
export function useDay0() {
  const queryClient = useQueryClient()
  const { data: user } = useUserData()
  const accountsQuery = useAccounts()
  const [version, setVersion] = useState(0)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const userId = user?.id

  // read on every render, not memoised: forms are saved without a re-render, and a form mounted
  // again (after a load error) must seed from what was typed last
  void version
  const stored: Day0Draft | null = userId ? loadDraft(userId) : null
  // a form kept for a step answered some other way (another device, a queued plan write, a save
  // whose answer was lost) is the past: the step seeds from what the server holds
  const progress = onboardingProgress(user)
  const draft: Day0Draft | null =
    stored && stored.forms
      ? {
          ...stored,
          forms: Object.fromEntries(
            Object.entries(stored.forms).filter(([step]) => progress !== null && storedStepState(progress, step as Day0Step) !== 'done'),
          ),
        }
      : stored

  const current = useCallback((): Day0Draft => (userId ? loadDraft(userId) : null) ?? emptyDraft(), [userId])

  const persist = useCallback(
    (d: Day0Draft) => {
      if (userId) {
        saveDraft(userId, d)
        setVersion((v) => v + 1)
      }
    },
    [userId],
  )

  // Called on every change of a step's form; the page does not re-read it, so nothing re-renders.
  // A step answered or an onboarding completed meanwhile (an icon suggestion landing after the
  // save, another tab) keeps nothing: the form would outlive the step it belongs to.
  const saveForm = useCallback(
    <S extends keyof Day0Forms>(step: S, form: Day0Forms[S]) => {
      const cached = queryClient.getQueryData<CurrentUserDto>(queryKeys.user)
      if (!userId || cached?.id !== userId) return
      // a tab still showing a user signed out (or replaced) in another tab keeps nothing
      const sessionUser = getSessionUserId()
      if (!hasToken() || (sessionUser !== null && sessionUser !== userId) || isDraftFinished(userId)) return
      const progress = onboardingProgress(cached)
      if (progress === null || storedStepState(progress, step) === 'done') return
      storeForm(userId, step, form)
    },
    [userId, queryClient],
  )

  // `submit` records the form in the draft; `call` sends it under the step's key.
  const runStep = useCallback(
    async <T extends { user: CurrentUserDto }>(
      step: Day0Step,
      submit: (d: Day0Draft) => void,
      call: (key: string) => Promise<T>,
      answered?: (d: Day0Draft, result: T) => void,
    ): Promise<T | undefined> => {
      if (!userId) {
        return undefined
      }
      // a tab whose session now belongs to another user writes nothing, not even the form
      const sessionUser = getSessionUserId()
      if (sessionUser !== null && sessionUser !== userId) {
        const err = new StepSessionChangedError()
        setError(err)
        throw err
      }
      setPending(true)
      setError(null)
      try {
        const d = current()
        submit(d)
        persist(d)
        let result: T
        try {
          result = await sendStep(queryClient, userId, step, call)
        } catch (err) {
          // the step may have committed with its answer lost: every list it writes is refetched,
          // and the refetched user shows the step done
          void queryClient.invalidateQueries({ predicate: notAppsDuringRecovery(queryClient) })
          throw err
        }
        writeUser(queryClient, result.user, 'mutation')
        const done = current()
        answered?.(done, result)
        delete done.keys[step]
        // the saved form is the server's now: a later visit seeds from what it holds
        if (done.forms) delete done.forms[step]
        persist(done)
        return result
      } catch (err) {
        setError(err)
        throw err
      } finally {
        setPending(false)
      }
    },
    [userId, current, persist, queryClient],
  )

  // `review` holds existing categories whose archived state the user flipped or whose icon they picked.
  const saveCategories = useCallback(
    async (rows: CategoryRow[], order?: string[], offered?: string[], review: CategoryReview = { archive: [], restore: [] }) => {
      let offeredDefaults: string[] = []
      const result = await runStep(
        'categories',
        (d) => {
          d.categoryRows = rows
          d.categoryOrder = order ?? []
          d.categoryIcons = Object.fromEntries((review.icons ?? []).map((c) => [c.id, c.icon]))
          d.offeredDefaults ??= offered ?? []
          offeredDefaults = d.offeredDefaults
        },
        (key) =>
          saveOnboardingCategories({
            categories: rows.map((r) => ({ key: r.key, name: r.name, type: r.type, icon: r.icon })),
            ...(order && order.length > 0 ? { order } : {}),
            ...(review.archive.length > 0 ? { archive: review.archive } : {}),
            ...(review.restore.length > 0 ? { restore: review.restore } : {}),
            ...(review.icons && review.icons.length > 0 ? { icons: review.icons } : {}),
          }, { idempotencyKey: key }),
        (d, res) => {
          d.budgetId = res.budgetId || d.budgetId
          delete d.categoryIcons
        },
      )
      if (!result) {
        return
      }
      void queryClient.invalidateQueries({ queryKey: queryKeys.categories })
      void queryClient.invalidateQueries({ queryKey: queryKeys.budgets })
      void queryClient.invalidateQueries({ queryKey: queryKeys.budget })
      void queryClient.invalidateQueries({ queryKey: queryKeys.budgetPlan })
      // rows saved on the ring get their icon from the server shortly after
      if (rows.some((r) => r.icon === placeholderIcon)) scheduleIconRefresh(queryClient, 'category', placeholderIcon)
      if (order && order.length > 0) {
        trackEvent(METRICS.CATEGORY_ORDER_LIST)
      }
      // a default removed and re-added under its own name counts as removed plus custom
      const kept = new Set(rows.flatMap((r) => (r.defaultKey ? [r.defaultKey] : [])))
      for (const category of offeredDefaults.filter((k) => !kept.has(k))) {
        trackEvent(METRICS.ONBOARDING_CATEGORY_REMOVED, { category })
      }
      trackEvent(METRICS.ONBOARDING_CATEGORIES_COMPLETE, {
        renamed: rows.filter((r) => r.defaultKey && !r.labelKey).map((r) => r.defaultKey).join(','),
        custom: rows.filter((r) => !r.defaultKey).length,
        offered: offeredDefaults.length,
        archived: review.archive.length,
        restored: review.restore.length,
        iconChanged: review.icons?.length ?? 0,
      })
    },
    [runStep, queryClient],
  )

  // `rows` lists the user's existing accounts too (with accountId): their currencies stay
  // visible, but only the new rows are created.
  const saveAccounts = useCallback(
    async (rows: AccountRow[], extraCurrencyIds: Id[], mainCurrencyId: Id, review: AccountReview = { hide: [], unhide: [] }) => {
      const fresh = rows.filter((r) => !r.accountId)
      const result = await runStep(
        'accounts',
        (d) => {
          d.rows = rows
          d.extraCurrencyIds = extraCurrencyIds
          d.mainCurrencyId = mainCurrencyId
          d.accountIcons = Object.fromEntries((review.icons ?? []).map((c) => [c.id, c.icon]))
        },
        (key) =>
          saveOnboardingAccounts({
            accounts: fresh.map((r) => ({ key: r.key, name: r.name, balance: r.balance, currencyId: r.currencyId, icon: r.icon })),
            currencyIds: [...new Set([...extraCurrencyIds, ...rows.map((r) => r.currencyId)])],
            mainCurrencyId,
            ...(review.hide.length > 0 ? { hide: review.hide } : {}),
            ...(review.unhide.length > 0 ? { unhide: review.unhide } : {}),
            ...(review.currencies && review.currencies.length > 0 ? { currencies: review.currencies } : {}),
            ...(review.balances && review.balances.length > 0 ? { balances: review.balances } : {}),
            ...(review.icons && review.icons.length > 0 ? { icons: review.icons } : {}),
          }, { idempotencyKey: key }),
        (d, res) => {
          d.budgetId = res.budgetId || d.budgetId
          delete d.accountIcons
        },
      )
      if (!result) {
        return
      }
      // accounts, folders, visible currencies, the profile currency and the budget all moved
      void queryClient.invalidateQueries({ predicate: (q) => notUser(q) && notAppsDuringRecovery(queryClient)(q) })
      if (fresh.some((r) => r.icon === placeholderIcon)) scheduleIconRefresh(queryClient, 'account', placeholderIcon)
      const selected = new Set([mainCurrencyId, ...extraCurrencyIds, ...rows.map((r) => r.currencyId)])
      trackEvent(METRICS.ONBOARDING_ACCOUNTS_COMPLETE, {
        accounts: fresh.length,
        currencies: selected.size,
        hidden: review.hide.length,
        shown: review.unhide.length,
        currencyChanged: review.currencies?.length ?? 0,
        balanceChanged: review.balances?.length ?? 0,
        iconChanged: review.icons?.length ?? 0,
      })
    },
    [runStep, queryClient],
  )

  // `amounts` are the rows to write: blank and unchanged ones are left out by the caller.
  const savePlan = useCallback(
    async (budgetId: Id, amounts: { categoryId: Id; amount: string }[]) => {
      const result = await runStep(
        'plan',
        () => undefined,
        (key) => saveOnboardingPlan({ budgetId, amounts }, { idempotencyKey: key }),
        (d, res) => {
          d.budgetId = res.budgetId
        },
      )
      if (!result) {
        return
      }
      if (amounts.length > 0) {
        void queryClient.invalidateQueries({ queryKey: queryKeys.budget })
        void queryClient.invalidateQueries({ queryKey: queryKeys.budgetPlan })
      }
      trackEvent(METRICS.ONBOARDING_PLAN_COMPLETE, { rows: amounts.length })
    },
    [runStep, queryClient],
  )

  return { draft, ready: Boolean(user) && !accountsQuery.isPending, saveCategories, saveAccounts, savePlan, saveForm, pending, error }
}
