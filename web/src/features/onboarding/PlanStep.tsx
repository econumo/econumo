import { useEffect, useState, type ReactNode } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { getBudgetPlan } from '@/api/budget'
import { getOnboardingPlanSuggestions } from '@/api/onboarding'
import type { CategoryDto } from '@/api/dto/category'
import { UserOptions } from '@/api/dto/user'
import type { Id } from '@/api/types'
import { queryKeys } from '@/app/queryKeys'
import { Button } from '@/components/ui/button'
import { EntityIcon } from '@/components/EntityIcon'
import { useCategories } from '@/features/classifications/queries'
import { canEditBudget, useBudgets } from '@/features/budgets/queries'
import { budgetCurrentPeriod, localDate } from '@/features/budgets/period'
import { useCurrencies } from '@/features/currencies/queries'
import { userOption, useUserData } from '@/features/user/queries'
import { apiErrorMessage } from '@/lib/apiError'
import { cmp } from '@/lib/decimal'
import { decimalInput, parseBalance, relocalize } from './balance'
import type { PlanForm } from './draft'
import { rowTile } from './CategoriesStep'
import type { StepBodyProps } from './OnboardingPage'
import { StepLoadError } from './StepLoadError'
import { useDay0 } from './useDay0'
import { StepFooter } from './StepFooter'

export function PlanStep({ onDone, onSkip, onGoTo }: StepBodyProps) {
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const day0 = useDay0()
  const { data: user } = useUserData()
  const currencies = useCurrencies()
  const categories = useCategories()
  const budgets = useBudgets()
  // amounts typed for one budget's period, kept across a reload; another budget or period starts afresh
  const [typed, setTyped] = useState<PlanForm | null>(null)
  // the stored amounts are taken once the user (whose draft holds them) is known
  const [seeded, setSeeded] = useState(false)
  if (!seeded && user) {
    setSeeded(true)
    const kept = day0.draft?.forms?.plan
    if (kept && typed === null) {
      const amounts = Object.fromEntries(Object.entries(kept.amounts).map(([id, v]) => [id, relocalize(v, kept.locale, i18n.language)]))
      setTyped({ ...kept, locale: i18n.language, amounts })
    }
  }
  const [saving, setSaving] = useState(false)
  const [skipping, setSkipping] = useState(false)
  const [saveError, setSaveError] = useState<unknown>(null)

  // The budget the categories or accounts step answered with, else the user's default one
  // (the budget option, else the first own or accepted budget the user may edit). A user who skipped the
  // accounts step may have none: the server creates the budget once there is an account.
  // a cached list may predate the budget a step (or another device) just created
  useEffect(() => {
    void queryClient.invalidateQueries({ queryKey: queryKeys.budgets })
  }, [queryClient])
  // save-plan needs update access, so a budget shared read-only (guest) is never planned here
  const usable = (budgets.data ?? []).filter(
    (b) =>
      b.isArchived === 0 &&
      canEditBudget(b, user?.id) &&
      (b.ownerUserId === user?.id || b.access.some((a) => a.user.id === user?.id && a.isAccepted === 1)),
  )
  const meta =
    usable.find((b) => b.id === day0.draft?.budgetId) ?? usable.find((b) => b.id === userOption(user, UserOptions.BUDGET)) ?? usable[0]
  const budgetId = meta?.id ?? null
  // a budget may start its months on another day: its current period is the one to plan
  const period = meta ? budgetCurrentPeriod(meta) : null
  const edits: Record<Id, string> = typed !== null && typed.budgetId === budgetId && typed.period === period ? typed.amounts : {}
  const { saveForm } = day0
  useEffect(() => {
    if (typed) saveForm('plan', typed)
  }, [typed, saveForm])
  // get-budget lists expense categories only; the plan carries both kinds,
  // with "" for a category that has no plan this month
  const plan = useQuery({
    queryKey: [...queryKeys.budgetPlan, budgetId ?? 'none', period ?? 'none', 1],
    queryFn: () => getBudgetPlan(budgetId as Id, period as string, 1),
    enabled: budgetId !== null && period !== null,
  })
  // what the last three months suggest per category; a failure only loses the prefill
  const suggestions = useQuery({
    queryKey: [...queryKeys.budgetPlan, 'suggestions', budgetId ?? 'none'],
    queryFn: () => getOnboardingPlanSuggestions(budgetId as Id),
    enabled: budgetId !== null,
    retry: false,
  })
  // taken once, the first time they arrive for this budget, so a later refetch never moves a prefilled input
  const [prefill, setPrefill] = useState<{ budgetId: Id; amounts: Map<Id, string> } | null>(null)
  useEffect(() => {
    const data = suggestions.data
    if (!data || budgetId === null || data.budgetId !== budgetId || prefill?.budgetId === budgetId) return
    setPrefill({ budgetId, amounts: new Map(data.items.map((i) => [i.categoryId, i.amount])) })
  }, [suggestions.data, budgetId, prefill])

  const pending = saving || skipping
  // every state keeps Skip reachable, so a step that cannot load never traps the user
  const frame = (body: ReactNode, save?: { onSave: () => void; disabled: boolean }) => (
    <section className="flex flex-col gap-2">
      <h2 className="text-2xl font-normal">{t('onboarding.plan_step.heading')}</h2>
      {body}
      <StepFooter>
        <Button
          type="button"
          variant="ghost"
          disabled={pending}
          onClick={() => {
            setSkipping(true)
            void onSkip().finally(() => setSkipping(false))
          }}
        >
          {t('onboarding.skip')}
        </Button>
        <Button type="button" disabled={pending || !save || save.disabled} onClick={save?.onSave}>
          {t('onboarding.save_continue')}
        </Button>
      </StepFooter>
    </section>
  )

  if (budgets.isError) return frame(<StepLoadError error={budgets.error} onRetry={() => void budgets.refetch()} />)
  if (!meta) {
    if (!day0.ready || budgets.isPending || budgets.isFetching) return frame(null)
    return frame(
      <div className="flex flex-col items-start gap-3">
        <p className="text-sm text-muted-foreground">{t('onboarding.plan_step.needs_account')}</p>
        <Button type="button" variant="outline" onClick={() => onGoTo?.('accounts')}>
          {t('onboarding.plan_step.add_account')}
        </Button>
      </div>,
    )
  }
  if (plan.isError) return frame(<StepLoadError error={plan.error} onRetry={() => void plan.refetch()} />)
  if (categories.isError) return frame(<StepLoadError error={categories.error} onRetry={() => void categories.refetch()} />)
  if (!plan.data || !categories.data || period === null) return frame(null)

  // a category is its own element id; one inside an envelope is planned with the envelope
  const planned = new Map(plan.data.structure.elements.map((e) => [e.id, e.cells[0]?.planned ?? '']))
  const inEnvelopes = new Set(plan.data.structure.elements.flatMap((e) => e.children.map((c) => c.id)))
  const own = categories.data.filter((c) => c.ownerUserId === user?.id && c.isArchived === 0 && !inEnvelopes.has(c.id))
  const income = own.filter((c) => c.type === 'income')
  const expenses = own.filter((c) => c.type === 'expense')
  const rows = [...income, ...expenses]

  const stored = (c: CategoryDto) => planned.get(c.id) ?? ''
  // a stored plan wins over a suggestion, and anything typed wins over both, even if typed before they loaded
  const suggested = (c: CategoryDto) => (prefill?.budgetId === budgetId ? (prefill.amounts.get(c.id) ?? '') : '')
  const valueOf = (c: CategoryDto) => edits[c.id] ?? decimalInput(stored(c) !== '' ? stored(c) : suggested(c), i18n.language)
  const parsed = (c: CategoryDto): string | null => {
    const raw = valueOf(c).trim()
    if (raw === '') return ''
    // a plan is an amount to spend or to earn, never below zero
    return raw.startsWith('-') ? null : parseBalance(raw, i18n.language)
  }
  const invalid = new Set(rows.filter((c) => parsed(c) === null).map((c) => c.id))

  const budgetCurrencyId = plan.data.meta.currencyId
  // a category is planned in its element's currency, the budget's until the element carries another
  const elementCurrency = new Map(plan.data.structure.elements.map((e) => [e.id, e.currencyId]))
  const codeOf = (c: CategoryDto) => {
    const id = elementCurrency.get(c.id) || budgetCurrencyId
    return (currencies.data ?? []).find((x) => x.id === id)?.code ?? ''
  }
  const month = new Intl.DateTimeFormat(i18n.language, { month: 'long' }).format(localDate(period))

  const save = async () => {
    if (invalid.size > 0 || budgetId === null) return
    setSaving(true)
    setSaveError(null)
    try {
      const amounts = rows.flatMap((c) => {
        const amount = parsed(c)
        // a blank is never written; a typed zero is a plan of its own unless it is the stored one
        if (!amount || (stored(c) !== '' && cmp(amount, stored(c)) === 0)) return []
        return [{ categoryId: c.id, amount }]
      })
      await day0.savePlan(budgetId, amounts)
      await onDone()
    } catch (err) {
      setSaveError(err)
    } finally {
      setSaving(false)
    }
  }

  const group = (list: CategoryDto[], title: string, testId: string) =>
    list.length === 0 ? null : (
      <section data-testid={testId}>
        <h3 className="mt-4 mb-1.5 text-xs tracking-wider text-muted-foreground uppercase">{title}</h3>
        <ul className="divide-y divide-border/60 overflow-hidden rounded-xl border bg-card">
          {list.map((c) => (
            <li key={c.id} className="flex items-center gap-3 px-3 py-2">
              <span className={rowTile}>
                <EntityIcon name={c.icon} className="text-lg" />
              </span>
              <span className="min-w-0 flex-1 truncate px-1">{c.name}</span>
              <input
                className="w-24 shrink-0 rounded-lg border bg-transparent px-2 py-1.5 text-right text-sm tabular-nums outline-none focus-visible:ring-2 focus-visible:ring-ring/50 aria-invalid:border-destructive sm:w-32"
                aria-label={c.name}
                inputMode="decimal"
                placeholder="0"
                value={valueOf(c)}
                aria-invalid={invalid.has(c.id)}
                onChange={(ev) => {
                  const value = ev.target.value
                  setTyped((prev) => ({
                    budgetId: meta.id,
                    period,
                    locale: i18n.language,
                    amounts: { ...(prev?.budgetId === meta.id && prev.period === period ? prev.amounts : {}), [c.id]: value },
                  }))
                }}
              />
              <span className="w-14 shrink-0 rounded-md border px-1.5 py-0.5 text-center text-xs text-muted-foreground" data-testid="plan-currency">
                {codeOf(c)}
              </span>
            </li>
          ))}
        </ul>
      </section>
    )

  return frame(
    <>
      <p className="text-sm text-muted-foreground">{t('onboarding.plan_step.subtext')}</p>

      {rows.length === 0 && (
        <div className="mt-4 flex flex-col items-start gap-3 rounded-xl border bg-card p-4">
          <p className="text-sm text-muted-foreground">{t('onboarding.plan_step.no_categories')}</p>
          <Button type="button" variant="outline" onClick={() => onGoTo?.('categories')}>
            {t('onboarding.plan_step.add_categories')}
          </Button>
        </div>
      )}
      {group(income, t('onboarding.plan_step.income', { month }), 'group-income')}
      {group(expenses, t('onboarding.plan_step.expenses', { month }), 'group-expense')}

      {invalid.size > 0 && <p className="text-sm text-destructive">{t('onboarding.plan_step.amount_invalid')}</p>}
      {saveError != null && (
        <p role="alert" className="text-sm text-destructive">
          {apiErrorMessage(saveError)}
        </p>
      )}
    </>,
    { onSave: () => void save(), disabled: invalid.size > 0 || rows.length === 0 },
  )
}
