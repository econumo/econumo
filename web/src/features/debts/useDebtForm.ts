import { useState } from 'react'
import type { CreateDebtDto, DebtDto, UpdateDebtDto } from '@/api/dto/debt'
import type { DebtSchedule } from '@/api/dto/debt'
import type { OpenDebtParams } from '@/app/uiStore'
import { tryNormalize } from '@/lib/decimal'
import { canonicalAmountText } from '@/lib/amountText'
import { editable } from '@/lib/money'
import type { NumberRecipe } from '@/lib/numberFormat/recipe'
import type { CurrencyLike, MoneyFormatter } from '@/lib/money'
import { isNotEmpty } from '@/lib/validation'
import { formatDate } from '@/lib/datetime'

export const SCHEDULE_ORDER: DebtSchedule[] = ['weekly', 'biweekly', 'monthly', 'bimonthly', 'quarterly', 'yearly', 'none']

/** the loan has no regular payment: the payment may be 0 and the last payment date reads "Return by" */
export const isNoFixed = (schedule: DebtSchedule): boolean => schedule === 'none'

export interface DebtCreateState {
  payment: string
  schedule: DebtSchedule
  /** Y-m-d, "" = none; asked only after the server says the loan cannot start
      before the end of the element's previous debt */
  startDate: string
  /** Return by a date (`none`): the whole amount and the day it is due back;
      the loan starts today, so the debt is created set up */
  amountBorrowed: string
  returnBy: string
}

export function initialCreateState(): DebtCreateState {
  return { payment: '', schedule: 'monthly', startDate: '', amountBorrowed: '', returnBy: '' }
}

/** Return by a date's own fields: the amount, and a return-by day after today */
export function returnByErrors(state: DebtCreateState, t: (key: string) => string, recipe: NumberRecipe): Record<string, string | undefined> {
  const required = t('common.validation.required_field')
  let lastPaymentDate = state.returnBy ? undefined : required
  if (state.returnBy && state.returnBy <= formatDate(new Date())) {
    lastPaymentDate = t('debts.form.return_by.after_today')
  }
  return {
    amountBorrowed: amountError(state.amountBorrowed, t, true, recipe),
    lastPaymentDate,
  }
}

/** A new debt carries no terms (the loan's facts come with Finish setup),
    except Return by a date, which is created set up in the one request. */
export function buildCreatePayload(state: DebtCreateState, params: OpenDebtParams, recipe: NumberRecipe): CreateDebtDto {
  if (isNoFixed(state.schedule)) {
    return {
      budgetId: params.budgetId,
      elementId: params.elementId,
      schedule: state.schedule,
      payment: '0',
      amountBorrowed: sentAmount(state.amountBorrowed, recipe),
      startDate: formatDate(new Date()),
      lastPaymentDate: state.returnBy,
    }
  }
  return {
    budgetId: params.budgetId,
    elementId: params.elementId,
    payment: sentPayment(state.payment, state.schedule, recipe),
    schedule: state.schedule,
    startDate: state.startDate || null,
  }
}

export function useDebtCreateForm() {
  const [form, setForm] = useState<DebtCreateState>(initialCreateState)
  const patch = (partial: Partial<DebtCreateState>) => setForm((prev) => ({ ...prev, ...partial }))
  return { form, patch }
}

/** everything the debt's Settings tab edits: its terms */
export interface DebtTermsState {
  /** the loan's facts: what was borrowed, from when, to when */
  amountBorrowed: string
  /** Y-m-d, "" until chosen */
  startDate: string
  /** Y-m-d, "" until chosen */
  lastPaymentDate: string
  payment: string
  schedule: DebtSchedule
}

export function initialTermsState(debt: DebtDto): DebtTermsState {
  return {
    amountBorrowed: debt.isSetUp === 1 ? editable(debt.amountBorrowed) : '',
    startDate: debt.startDate,
    lastPaymentDate: debt.lastPaymentDate,
    payment: editable(debt.payment),
    schedule: debt.schedule,
  }
}

/** A typed amount as a plain decimal string, null when it is not one; see
    canonicalAmountText for how it is read. */
export function plainAmount(raw: string, recipe: NumberRecipe): string | null {
  const canonical = canonicalAmountText(raw, recipe)
  return canonical === null ? null : tryNormalize(canonical)
}

/** a typed amount as a number, null while it is empty, half-typed or not a number */
function amountOf(raw: string, recipe: NumberRecipe): number | null {
  const plain = plainAmount(raw, recipe)
  const n = plain === null ? NaN : Number(plain)
  return Number.isFinite(n) ? n : null
}

/** How a typed amount with a "," or "." is read, written back in the display format ("= " and the amount):
    "1,500" and "1.500" read differently, and this shows which. null without a
    separator or when it is no amount. */
export function amountEcho(raw: string, currency: CurrencyLike | undefined, money: MoneyFormatter): string | null {
  const plain = /[.,]/.test(raw) ? plainAmount(raw, money.recipe) : null
  return plain === null ? null : `= ${money.exact(plain, currency)}`
}

/** a typed amount as sent: the plain decimal, or the text as typed for the server to refuse */
function sentAmount(raw: string, recipe: NumberRecipe): string {
  return plainAmount(raw, recipe) ?? raw.trim()
}

/** the payment as sent: no fixed payments take a blank one as 0 */
function sentPayment(raw: string, schedule: DebtSchedule, recipe: NumberRecipe): string {
  return isNoFixed(schedule) && raw.trim() === '' ? '0' : sentAmount(raw, recipe)
}

/** the payment's error: blank and 0 are fine without fixed payments, else it must be positive */
export function paymentError(raw: string, schedule: DebtSchedule, t: (key: string) => string, recipe: NumberRecipe): string | undefined {
  return isNoFixed(schedule) && raw.trim() === '' ? undefined : amountError(raw, t, !isNoFixed(schedule), recipe)
}

/** a required amount's error: blank, not a number, or below the floor */
export function amountError(raw: string, t: (key: string) => string, positive: boolean, recipe: NumberRecipe): string | undefined {
  if (!isNotEmpty(raw)) {
    return t('common.validation.required_field')
  }
  const n = amountOf(raw, recipe)
  if (n === null || n < 0 || (positive && n === 0)) {
    return t('common.validation.invalid_number')
  }
  return undefined
}

// "1 090" typed over a stored 1090 is the same amount
const sameAmount = (a: string, b: string, recipe: NumberRecipe): boolean => sentAmount(a, recipe) === sentAmount(b, recipe)

/** a fact of the loan (other than its start date, always sent) typed differently */
function factsTouched(form: DebtTermsState, initial: DebtTermsState, recipe: NumberRecipe): boolean {
  return (
    !sameAmount(form.amountBorrowed, initial.amountBorrowed, recipe) ||
    sentPayment(form.payment, form.schedule, recipe) !== sentPayment(initial.payment, initial.schedule, recipe) ||
    form.schedule !== initial.schedule ||
    form.lastPaymentDate !== initial.lastPaymentDate
  )
}

/** the loan's facts are asked together: once one is typed, or the debt is set up */
export function factsAsked(form: DebtTermsState, debt: DebtDto): boolean {
  return debt.isSetUp === 1 || isNotEmpty(form.amountBorrowed) || form.lastPaymentDate !== ''
}

/** The one update the Settings tab saves. The loan's facts go only when one
    was touched, all of them then, so the server reads them as one correction,
    and a set-up debt's start date only when changed (left out, the server
    keeps it). A debt not set up always sends its start date: it says which
    payments count, and null clears it. */
export function buildTermsPayload(form: DebtTermsState, initial: DebtTermsState, debt: DebtDto, recipe: NumberRecipe): UpdateDebtDto {
  const setUp = debt.isSetUp === 1
  const base = {
    id: debt.id,
    ...(!setUp || form.startDate !== initial.startDate ? { startDate: form.startDate || null } : {}),
  }
  const facts = { amountBorrowed: sentAmount(form.amountBorrowed, recipe), lastPaymentDate: form.lastPaymentDate }
  if (!setUp) {
    // without the loan's facts the save only updates payment, repeats and start date
    const complete = isNotEmpty(form.amountBorrowed) && form.lastPaymentDate !== ''
    return { ...base, payment: sentPayment(form.payment, form.schedule, recipe), schedule: form.schedule, ...(complete ? facts : {}) }
  }
  if (!factsTouched(form, initial, recipe)) {
    return base
  }
  return { ...base, ...facts, payment: sentPayment(form.payment, form.schedule, recipe), schedule: form.schedule }
}

export function useDebtTermsForm(debt: DebtDto) {
  const [initial] = useState(() => initialTermsState(debt))
  const [form, setForm] = useState<DebtTermsState>(initial)
  const patch = (partial: Partial<DebtTermsState>) => setForm((prev) => ({ ...prev, ...partial }))
  const reset = () => setForm(initial)
  const dirty = (Object.keys(initial) as (keyof DebtTermsState)[]).some((key) => form[key] !== initial[key])
  return { form, initial, patch, reset, dirty }
}
