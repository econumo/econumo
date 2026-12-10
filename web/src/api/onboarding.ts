import { api, apiUrl, writeConfig, type WriteOptions } from './client'
import type { CurrentUserDto } from './dto/user'
import type { Id } from './types'

interface Envelope<T> {
  data: T
}

// Each Day 0 step is one server transaction: it creates the rows, marks the
// step done in the onboarding option and answers with the updated user. A
// reused Idempotency-Key answers the 409 replay; a call under a fresh key for a
// step already done writes nothing and answers with the current state.

export interface OnboardingCategoryRowForm {
  key: string
  name: string
  type: 'expense' | 'income'
  icon: string
}

export interface SaveCategoriesForm {
  categories: OnboardingCategoryRowForm[]
  // existing category ids and row keys, each type in display order; absent leaves the order alone
  order?: string[]
  // own category ids to archive / bring back; absent leaves them alone
  archive?: Id[]
  restore?: Id[]
  // own existing categories repainted; absent leaves every icon alone
  icons?: IconChange[]
}

export interface IconChange {
  id: Id
  icon: string
}

export interface SaveCategoriesResult {
  user: CurrentUserDto
  categories: Record<string, Id>
  budgetId: Id | ''
}

export async function saveOnboardingCategories(form: SaveCategoriesForm, opts?: WriteOptions): Promise<SaveCategoriesResult> {
  const response = await api.post<Envelope<SaveCategoriesResult>>(apiUrl('/api/v1/onboarding/save-categories'), form, writeConfig(opts))
  return response.data.data
}

export interface OnboardingAccountRowForm {
  key: string
  name: string
  balance: string
  currencyId: Id
  icon: string
}

export interface SaveAccountsForm {
  accounts: OnboardingAccountRowForm[]
  currencyIds: Id[]
  mainCurrencyId: Id
  // own account ids: hide moves them into the hidden Archive folder and out of the budget, unhide brings them back
  hide?: Id[]
  unhide?: Id[]
  // own existing accounts moved to another currency (a CSV import creates them in the instance base currency)
  currencies?: AccountCurrencyChange[]
  // own existing accounts' new balances: the server books the difference as a Balance adjustment
  balances?: AccountBalanceChange[]
  // own existing accounts repainted
  icons?: IconChange[]
}

export interface AccountBalanceChange {
  accountId: Id
  balance: string
}

export interface AccountCurrencyChange {
  accountId: Id
  currencyId: Id
}

export interface SaveAccountsResult {
  user: CurrentUserDto
  accounts: Record<string, Id>
  budgetId: Id | ''
}

// When the server has an AI provider it flags the new savings accounts in the background afterwards.
export async function saveOnboardingAccounts(form: SaveAccountsForm, opts?: WriteOptions): Promise<SaveAccountsResult> {
  const response = await api.post<Envelope<SaveAccountsResult>>(apiUrl('/api/v1/onboarding/save-accounts'), form, writeConfig(opts))
  return response.data.data
}

export interface SavePlanForm {
  budgetId?: Id
  // limits of the budget's current period; "0" is a real zero plan
  amounts: { categoryId: Id; amount: string }[]
}

export interface SavePlanResult {
  user: CurrentUserDto
  budgetId: Id
}

export async function saveOnboardingPlan(form: SavePlanForm, opts?: WriteOptions): Promise<SavePlanResult> {
  const response = await api.post<Envelope<SavePlanResult>>(apiUrl('/api/v1/onboarding/save-plan'), form, writeConfig(opts))
  return response.data.data
}

export interface FinishImportResult {
  user: CurrentUserDto
  // the budget the call created, or the user's existing default one; '' without any account
  budgetId: Id | ''
}

export interface FinishImportForm {
  // the accounts the import created; the server adds those that are still the caller's own and visible
  accountIds: Id[]
}

// The first call during onboarding creates the budget when the user has none and, with an AI
// provider, sets icons and savings flags and creates debts from loan categories in the background.
// Every call adds the import's accounts to the default budget; once onboarding is over it writes nothing.
export async function finishOnboardingImport(form: FinishImportForm, opts?: WriteOptions): Promise<FinishImportResult> {
  const response = await api.post<Envelope<FinishImportResult>>(apiUrl('/api/v1/onboarding/finish-import'), form, writeConfig(opts))
  return response.data.data
}

export type NotificationsStepState = 'handoff' | 'skipped' | 'done'

// handoff writes the pending marker only while the step is unanswered, skipped only while it is
// not done; done leaves the daily reminder setting alone.
export async function setOnboardingNotificationsStep(state: NotificationsStepState, opts?: WriteOptions): Promise<CurrentUserDto> {
  const response = await api.post<Envelope<{ user: CurrentUserDto }>>(apiUrl('/api/v1/onboarding/set-notifications-step'), { state }, writeConfig(opts))
  return response.data.data.user
}

export interface TurnOnReminderResult {
  user: CurrentUserDto
  // true only when this call switched the reminder on
  turnedOn: boolean
}

// Switches the daily reminder on and marks the step done, only while the step is unanswered or its hand-off pending.
export async function turnOnOnboardingReminder(opts?: WriteOptions): Promise<TurnOnReminderResult> {
  const response = await api.post<Envelope<TurnOnReminderResult>>(apiUrl('/api/v1/onboarding/turn-on-reminder'), {}, writeConfig(opts))
  return response.data.data
}

export interface PlanSuggestions {
  budgetId: Id | ''
  // a decimal string per category with spending (or income) in at least two of the last three months
  items: { categoryId: Id; amount: string }[]
}

export async function getOnboardingPlanSuggestions(budgetId: Id): Promise<PlanSuggestions> {
  const response = await api.get<Envelope<PlanSuggestions>>(apiUrl('/api/v1/onboarding/get-plan-suggestions'), { params: { budgetId } })
  return response.data.data
}

export interface SuggestIconParams {
  kind: 'category' | 'account' | 'envelope'
  name: string
  type?: 'expense' | 'income'
  // the account's currency code
  currency?: string
  // icons the user already shows that the suggestion should not repeat (the server ignores it for accounts)
  exclude?: string[]
}

// The icon the server's AI provider picks for a name being typed; '' when there is none (no
// provider, over the per-user limit, a failed or late answer). Never an error for those.
export async function suggestIcon(params: SuggestIconParams, signal?: AbortSignal): Promise<string> {
  const { exclude, ...rest } = params
  const query = exclude && exclude.length > 0 ? { ...rest, exclude: exclude.join(',') } : rest
  const response = await api.get<Envelope<{ icon: string }>>(apiUrl('/api/v1/onboarding/suggest-icon'), { params: query, signal })
  return response.data.data.icon
}

