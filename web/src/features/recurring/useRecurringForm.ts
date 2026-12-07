import { useMemo, useRef, useState } from 'react'
import { v7 as uuidv7 } from 'uuid'
import type { AccountDto } from '@/api/dto/account'
import type { CreateRecurringDto, RecurringSchedule } from '@/api/dto/recurring'
import type { Id } from '@/api/types'
import type { TransactionType } from '@/api/dto/transaction'
import type { OpenRecurringParams } from '@/app/uiStore'
import { formatDate, formatDateTime, parseDateTime } from '@/lib/datetime'
import { normalizeNumber } from '@/lib/money'
import { realIdOf } from '@/features/pendingWrites/tempIds'
import { evaluatedAmount } from '@/features/transactions/useTransactionForm'

export interface RecurringFormState {
  id: Id
  isNew: boolean
  type: TransactionType
  accountId: Id | null
  accountRecipientId: Id | null
  amount: string
  categoryId: Id | null
  payeeId: Id | null
  tagId: Id | null
  labelIds: Id[]
  description: string
  schedule: RecurringSchedule
  nextPaymentAt: string
  /** the last day a payment may fall on (`Y-m-d 00:00:00`); null repeats forever */
  endsAt: string | null
  /** the source transaction's date when the template is created FROM one; the
      next payment derives from it (anchor + one interval) and re-derives when
      the schedule changes. Null once the user picks a date by hand — a manual
      choice must not be clobbered by a later schedule change — and for the
      from-scratch and edit flows, which have no anchor. */
  anchorDate: string | null
  /** the source transaction's id when the template is created FROM one; sent
      on create so the backend links that transaction to the new template */
  sourceTransactionId: Id | null
}

const SCHEDULE_STEP: Record<RecurringSchedule, { days: number } | { months: number }> = {
  weekly: { days: 7 },
  biweekly: { days: 14 },
  monthly: { months: 1 },
  bimonthly: { months: 2 },
  quarterly: { months: 3 },
  yearly: { months: 12 },
}

// nextFromAnchor returns anchor + one schedule interval, day-granular. Month
// steps clamp to the target month's end (Jan 31 + 1 month = Feb 28), mirroring
// the backend's scheduled-day clamping.
export function nextFromAnchor(anchor: string, schedule: RecurringSchedule): string {
  const d = parseDateTime(anchor)
  const step = SCHEDULE_STEP[schedule]
  if ('days' in step) {
    d.setDate(d.getDate() + step.days)
  } else {
    const day = d.getDate()
    d.setDate(1)
    d.setMonth(d.getMonth() + step.months)
    const daysInMonth = new Date(d.getFullYear(), d.getMonth() + 1, 0).getDate()
    d.setDate(Math.min(day, daysInMonth))
  }
  return `${formatDate(d)} 00:00:00`
}

// unlike TransactionForm's seedAmount, this does NOT pad to the account's
// fraction digits — a recurring template's amount is re-entered on every
// post, so the prefill should echo the stored value verbatim (42.5 stays
// "42.5", not "42.50"), trimmed of float noise via normalizeNumber
const seedAmount = (value: string | null | undefined): string => (value === null || value === undefined ? '' : normalizeNumber(value))

export function initialRecurringFormState(params: OpenRecurringParams, accounts: AccountDto[]): RecurringFormState {
  const rt = params.recurring
  if (rt) {
    return {
      id: rt.id,
      isNew: false,
      type: rt.type,
      accountId: rt.accountId,
      accountRecipientId: rt.accountRecipientId,
      amount: seedAmount(rt.amount),
      categoryId: rt.categoryId,
      payeeId: rt.payeeId,
      tagId: rt.tagId,
      // update-recurring-transaction REPLACES the stored label set, so an edit
      // has to carry the current ids through or saving would detach them
      labelIds: rt.labelIds ?? [],
      description: rt.description,
      schedule: rt.schedule,
      nextPaymentAt: rt.nextPaymentAt,
      endsAt: rt.endsAt ?? null,
      anchorDate: null,
      sourceTransactionId: null,
    }
  }
  const tx = params.fromTransaction
  if (tx) {
    return {
      id: uuidv7(),
      isNew: true,
      type: tx.type,
      accountId: tx.accountId,
      accountRecipientId: tx.accountRecipientId,
      amount: seedAmount(tx.amount),
      categoryId: tx.categoryId,
      payeeId: tx.payeeId,
      tagId: tx.tagId,
      labelIds: tx.labelIds ?? [],
      description: tx.description,
      schedule: 'monthly',
      // the source transaction anchors the schedule: the next payment is one
      // interval after it, not today
      nextPaymentAt: nextFromAnchor(tx.date, 'monthly'),
      endsAt: null,
      anchorDate: tx.date,
      sourceTransactionId: tx.id,
    }
  }
  return {
    id: uuidv7(),
    isNew: true,
    type: 'expense',
    accountId: params.accountId ?? accounts[0]?.id ?? null,
    accountRecipientId: null,
    amount: '',
    categoryId: null,
    payeeId: null,
    tagId: null,
    labelIds: [],
    description: '',
    schedule: 'monthly',
    nextPaymentAt: formatDateTime(new Date()),
    endsAt: null,
    anchorDate: null,
    sourceTransactionId: null,
  }
}

export function buildRecurringPayload(form: RecurringFormState): CreateRecurringDto {
  const isTransfer = form.type === 'transfer'
  return {
    type: form.type,
    accountId: form.accountId as Id,
    accountRecipientId: isTransfer ? form.accountRecipientId : null,
    amount: evaluatedAmount(form.amount),
    categoryId: isTransfer ? null : form.categoryId,
    payeeId: isTransfer ? null : form.payeeId,
    tagId: isTransfer ? null : form.tagId,
    // a transfer template carries no classification; [] (never null) so the
    // replace-everything write clears whatever the template held before
    labelIds: isTransfer ? [] : form.labelIds,
    description: form.description || '',
    schedule: form.schedule,
    nextPaymentAt: form.nextPaymentAt,
    // update-recurring-transaction replaces the end date, so an edit always
    // carries it (null clears it)
    endsAt: form.endsAt,
    // create-from-transaction only; edits never carry a source
    ...(form.sourceTransactionId ? { sourceTransactionId: realIdOf(form.sourceTransactionId) } : {}),
  }
}

export type RecurringField = keyof RecurringFormState

const sameField = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)

/**
 * `edit` is for user actions: it names the fields the action's own control
 * edits, and `onEdit` hears each of them that changed. Values the action
 * derives (a schedule change re-deriving the next payment) are not named.
 * `patch` is for automatic changes and reports nothing. `current` reads the
 * latest state, ahead of a re-render.
 */
export function useRecurringForm(params: OpenRecurringParams, accounts: AccountDto[], onEdit?: (field: RecurringField) => void) {
  const [form, setForm] = useState<RecurringFormState>(() => ({ ...initialRecurringFormState(params, accounts), ...params.overlay }))
  const latest = useRef(form)
  const apply = (next: RecurringFormState) => {
    latest.current = next
    setForm(next)
  }
  const patch = (partial: Partial<RecurringFormState>) => apply({ ...latest.current, ...partial })
  const edit = (change: Partial<RecurringFormState> | ((prev: RecurringFormState) => Partial<RecurringFormState>), fields: RecurringField[]) => {
    const prev = latest.current
    const next = { ...prev, ...(typeof change === 'function' ? change(prev) : change) }
    for (const field of fields) {
      if (!sameField(prev[field], next[field])) onEdit?.(field)
    }
    apply(next)
  }
  const current = () => latest.current

  const account = useMemo(() => accounts.find((a) => a.id === form.accountId), [accounts, form.accountId])
  const accountRecipient = useMemo(() => accounts.find((a) => a.id === form.accountRecipientId), [accounts, form.accountRecipientId])

  const setType = (type: TransactionType) => {
    edit({ type, categoryId: null }, ['type'])
  }

  // schedule changes re-derive the next payment from the anchor (the source
  // transaction's date), so switching monthly -> weekly moves e.g. Sep 17 back
  // to Aug 24 for an Aug 17 transaction. Without an anchor the date is the
  // user's own and stays put.
  const setSchedule = (schedule: RecurringSchedule) =>
    edit(
      (prev) => ({ schedule, ...(prev.anchorDate ? { nextPaymentAt: nextFromAnchor(prev.anchorDate, schedule) } : {}) }),
      ['schedule'],
    )

  return { form, patch, edit, current, setType, setSchedule, account, accountRecipient }
}
