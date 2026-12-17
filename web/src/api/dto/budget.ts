import type { Id } from '../types'
import type { UserDto } from './user'
import type { RecurringSchedule } from './recurring'

export type BudgetRole = 'owner' | 'admin' | 'user' | 'guest'

export interface BudgetAccessDto {
  user: UserDto
  role: BudgetRole
  isAccepted: 0 | 1
}

export interface BudgetMetaDto {
  id: Id
  ownerUserId: Id
  name: string
  /** full datetime Y-m-d H:i:s */
  startedAt: string
  /** last covered month as a full datetime, '' when the budget is open-ended */
  endedAt: string
  currencyId: Id
  isArchived: 0 | 1
  access: BudgetAccessDto[]
  /** the day (1-28) each budget month starts on; absent from older servers = 1 */
  periodStartDay?: number
}

export const BudgetElementType = { ENVELOPE: 0, CATEGORY: 1, TAG: 2, INCOME_CATEGORY: 3, INCOME_ENVELOPE: 4, SAVINGS: 5 } as const
export type BudgetElementType = (typeof BudgetElementType)[keyof typeof BudgetElementType]

export const isIncomeType = (t: BudgetElementType): boolean =>
  t === BudgetElementType.INCOME_CATEGORY || t === BudgetElementType.INCOME_ENVELOPE

/** income and savings amounts are plans to meet, not spending limits */
export const isPlannedType = (t: BudgetElementType): boolean => isIncomeType(t) || t === BudgetElementType.SAVINGS

/** the presentation-only element the backend emits for spending with no category */
export const UNCATEGORIZED_ID = 'uncategorized'

export interface BudgetChildElementDto {
  id: Id
  type: BudgetElementType
  name: string
  icon: string
  isArchived: 0 | 1
  /** decimal string (wire format, kept verbatim) */
  spent: string
  budgetSpent: string
  ownerUserId: Id
  /** recurring payments of the period not yet posted (parent currency, then
   *  budget currency); spent stays real money. Absent from older servers. */
  upcoming?: string
  budgetUpcoming?: string
}

/** the debt in force on an element in a period (amounts in the debt's currency,
 *  the element's): scheduledTotal and upcoming are the period's scheduled dues and
 *  those still to pay, closingBalance what is owed at its end, paymentsLeft how
 *  many remain (as of today in the current period, as on the debt's Overview;
 *  after the period in any other); payoffDate/basePayoffDate (Y-m-d, '' when none) and
 *  overpaymentLeft/baseOverpaymentLeft with and without the element's planned
 *  extras. While isSetUp is 0 there is no projection: closingBalance and the
 *  payoff figures are '', paymentsLeft 0, scheduledTotal and upcoming '0'. */
export interface ElementDebtDto {
  id: Id
  isSetUp: 0 | 1
  paymentsLeft: number
  payoffDate: string
  basePayoffDate: string
  closingBalance: string
  scheduledTotal: string
  upcoming: string
  isPaidOff: 0 | 1
  overpaymentLeft: string
  baseOverpaymentLeft: string
  /** no fixed payments: the balance over the periods to the return-by date; '' otherwise or when absent */
  monthlyToFinish?: string
}

export interface BudgetElementDto extends Omit<BudgetChildElementDto, 'ownerUserId'> {
  /** null = inherit the budget base currency */
  currencyId: Id | null
  folderId: Id | null
  position: number
  /** '' = no plan for the month (getBudget maps isBudgeted 0 to it), '0' = a plan of 0 */
  budgeted: string
  /** absent from older servers */
  isBudgeted?: 0 | 1
  available: string
  ownerUserId: Id | null
  children: BudgetChildElementDto[]
  /** a top-level expense category or envelope: the debt in force in the period
   *  (its active debt, or a paid-off one whose start..end covers it). The
   *  element's own figures stay its own; `upcoming` above is its recurring
   *  payments, `debt.upcoming` the scheduled dues. */
  debt?: ElementDebtDto
}

export type BudgetFolderSide = 'income' | 'expense'

export interface BudgetFolderDto {
  id: Id
  name: string
  position: number
  /** which section the folder belongs to, kept even while it is empty. Optional on
   *  the wire: servers older than this field omit it */
  side?: BudgetFolderSide
}

/** a label's period spend. No budgeted/available: a label never
 *  becomes a budget element or carries a limit. Amounts across labels
 *  deliberately overlap (one transaction can carry several) and do not sum
 *  to total spend. */
export interface LabelSpendDto {
  id: Id
  name: string
  icon: string
  isArchived: 0 | 1
  /** decimal string (wire format, kept verbatim), already in the budget currency */
  spent: string
  ownerUserId: Id
  /** per-category breakdown of this label's spend; unlike the labels
   *  themselves these DO sum to the label's own total. Optional on the wire:
   *  servers older than this release omit it. */
  children?: BudgetChildElementDto[]
  upcoming?: string
}

// nullable by period phase: future month = all null except holdings; current month = endBalance null
export interface BudgetBalanceDto {
  currencyId: Id
  startBalance: string | null
  endBalance: string | null
  income: string | null
  expenses: string | null
  exchanges: string | null
  holdings: string | null
}

export interface BudgetRateDto {
  currencyId: Id
  baseCurrencyId: Id
  rate: string
  /** date-only Y-m-d */
  periodStart: string
  periodEnd: string
}

// budget/get-transaction-list has its own wire shape: spentAt (not date),
// embedded category/payee/tag refs and a per-transaction currencyId
export interface BudgetTransactionDto {
  id: Id
  author: UserDto
  currencyId: Id
  /** decimal string (wire format, kept verbatim) */
  amount: string
  description: string
  category: { id: Id; name: string; icon: string } | null
  payee: { id: Id; name: string } | null
  tag: { id: Id; name: string } | null
  /** labels attached to the row; [] when none */
  labelIds?: Id[]
  /** full datetime Y-m-d H:i:s */
  spentAt: string
  /** only on rows of the transfers, income and savings selectors: whether the
   *  money arrived at or left the included (or savings) account;
   *  amount/currencyId are that side's */
  direction?: 'in' | 'out'
  /** only on rows of the income and savings selectors */
  type?: 'expense' | 'income' | 'transfer'
}

/** one projected occurrence of a recurring template in the budget transaction
 *  list: id is the template's, spentAt the occurrence's due date */
export interface BudgetUpcomingDto extends BudgetTransactionDto {
  templateId: Id
  schedule: RecurringSchedule
  accountId: Id
  accountName: string
  /** a transfer's receiving side, "" on other types (absent from older servers).
   *  Id and name are "" when the recipient is not a budget member; the amount
   *  is in currencyRecipientId, the recipient account's currency. */
  accountRecipientId?: Id
  accountRecipientName?: string
  amountRecipient?: string
  currencyRecipientId?: Id
  /** a transfer's source side: the template amount in the source account's
   *  currency (amount/currencyId are the listed side's, the recipient's on a
   *  transfer in); "" on other types, absent from older servers */
  amountSource?: string
  currencySourceId?: Id
  labelNames: string[]
  isNext: boolean
  isOverdue: boolean
  canEdit: boolean
}

/** budget/get-transaction-list: items are real transactions only */
export interface BudgetTransactionListDto {
  items: BudgetTransactionDto[]
  upcoming: BudgetUpcomingDto[]
}

export interface BudgetCommentDto {
  id: Id
  elementId: Id
  /** first of the month, Y-m-d */
  period: string
  comment: string
  author: UserDto
  /** frozen "Y-m-d H:i:s", server time */
  createdAt: string
  updatedAt: string
}

/** a savings account's monthly row; id is the account id */
export interface BudgetSavingsElementDto {
  id: Id
  type: BudgetElementType
  name: string
  icon: string
  currencyId: Id
  ownerUserId: Id
  isArchived: 0 | 1
  position: number
  /** decimal strings (wire format, kept verbatim); budgeted '' = no plan */
  budgeted: string
  isBudgeted?: 0 | 1
  spent: string
  available: string
  /** the account's balance at the end of the month: booked for a past month;
   *  from the current month on, booked plus every month's plan not yet met from
   *  the current month through this one. Absent from older servers. */
  closingBalance?: string
  /** the period's recurring change of the account not yet posted, measured like
   *  spent; already counted in closingBalance. Absent from older servers. */
  upcoming?: string
}

/** one of the requester's own member accounts */
export interface BudgetAccountFilterDto {
  id: Id
  removable: boolean
  /** optional: servers older than the savings release omit it */
  isSavings?: boolean
}

export interface BudgetDto {
  meta: BudgetMetaDto
  /** accounts is optional on the wire: servers older than the budget-membership
   *  release (a custom backend) omit it. */
  filters: { periodStart: string; periodEnd: string; accounts?: BudgetAccountFilterDto[] }
  balances: BudgetBalanceDto[]
  currencyRates: BudgetRateDto[]
  /** labels is optional on the wire: servers older than the labels release
   *  (a custom backend) omit it. */
  structure: {
    folders: BudgetFolderDto[]
    elements: BudgetElementDto[]
    labels?: LabelSpendDto[]
    /** optional: cached data from a server older than the savings release lacks it */
    savings?: BudgetSavingsElementDto[]
  }
}

/** per-month cell on a plan-view parent row. planned '' = no limit set that month. */
export interface PlanCellDto {
  actual: string
  planned: string
  /** savings rows only: the account's booked balance at the end of the month;
   *  absent from older servers */
  closingBalance?: string
  /** the month's recurring payments not yet posted, filed like actual; absent
   *  from older servers */
  upcoming?: string
  /** the debt in force on the row in this month, with its figures for the month */
  debt?: ElementDebtDto
}

/** per-month cell on a plan-view child row: children never carry their own limit. */
export interface PlanChildDto {
  id: Id
  type: BudgetElementType
  name: string
  icon: string
  isArchived: 0 | 1
  ownerUserId: Id
  cells: { actual: string; upcoming?: string }[]
}

export interface PlanElementDto {
  id: Id
  type: BudgetElementType
  name: string
  icon: string
  currencyId: Id
  isArchived: 0 | 1
  folderId: Id | null
  position: number
  ownerUserId: Id | null
  cells: PlanCellDto[]
  children: PlanChildDto[]
  /** the element's ACTIVE debt, figures for the caller's current period; a
   *  paid-off debt shows only in the cells of the months it was in force */
  debt?: ElementDebtDto
}

export interface PlanMonthRatesDto {
  /** date-only Y-m-d, first of the month */
  period: string
  rates: BudgetRateDto[]
}

/** one currency's transfers across the budget boundary in one window month:
 *  in = moved into included accounts, out = moved out of them (each side in
 *  its own account's currency); never planned */
export interface PlanTransferDto {
  currencyId: Id
  in: string
  out: string
}

export interface PlanMonthTransfersDto {
  /** date-only Y-m-d, first of the month */
  period: string
  /** [] for a month nothing crossed; budget currency first, then by id */
  items: PlanTransferDto[]
}

/** a savings account's plan-view row; id is the account id */
export interface PlanSavingsElementDto {
  id: Id
  type: BudgetElementType
  name: string
  icon: string
  currencyId: Id
  ownerUserId: Id
  isArchived: 0 | 1
  position: number
  cells: PlanCellDto[]
}

export interface PlanOpeningBalanceDto {
  currencyId: Id
  amount: string
}

/** one (month, account currency) net change of the savings accounts: every
 *  transaction on them, interest included — the savings rows' actuals, grouped
 *  by account currency. Only pairs with activity are listed; amounts are
 *  unconverted. */
export interface PlanSavingsFlowDto {
  /** date-only Y-m-d, first of the month */
  month: string
  currencyId: Id
  amount: string
}

export interface BudgetPlanDto {
  meta: BudgetMetaDto
  /** date-only Y-m-d, first of each month in the fetched window */
  months: string[]
  openingBalances: PlanOpeningBalanceDto[]
  currencyRates: PlanMonthRatesDto[]
  /** one entry per months[i] */
  transfers: PlanMonthTransfersDto[]
  structure: {
    folders: BudgetFolderDto[]
    elements: PlanElementDto[]
    /** optional: cached data from a server older than the savings release lacks it */
    savings?: PlanSavingsElementDto[]
  }
  /** optional for the same reason as structure.savings */
  savingsOpeningBalances?: PlanOpeningBalanceDto[]
  savingsFlows?: PlanSavingsFlowDto[]
  /** income minus expenses booked on the savings accounts, same shape as
   *  savingsFlows. The category rows count the everyday accounts only, so the
   *  combined balance adds this back. Optional for the same reason. */
  savingsIncomeExpense?: PlanSavingsFlowDto[]
}
