import type { Id } from '@/api/types'
import type { MergeConflict } from './mergeImported'

// accountId: the row stands for an account the user already has, so it is never created
// labelKey: a default the user has not renamed; its name follows the UI language
// iconPicked: the icon was chosen by hand, so no suggestion replaces it
// edited: what the user typed or picked themselves, the only fields carried onto an imported
// account of the same name; 'ambiguous' is a row from a draft written before the flags existed
export type EditFlag = true | 'ambiguous'
export type AccountRow = {
  key: string
  name: string
  balance: string
  currencyId: Id
  icon: string
  accountId?: Id
  labelKey?: string
  iconPicked?: boolean
  edited?: { balance?: EditFlag; currency?: EditFlag; icon?: true }
}
// iconPicked: as on an account row
export type CategoryRow = {
  key: string
  name: string
  type: 'expense' | 'income'
  icon: string
  labelKey?: string
  defaultKey?: string
  iconPicked?: boolean
}
export type Day0Step = 'categories' | 'accounts' | 'plan'
// A step's form as the user left it, unsaved changes included, so a reload brings it back.
// Existing entities' choices are kept as the wanted state, never as a difference from the
// server's, so a change made meanwhile elsewhere is never flipped back.
export type CategoriesForm = {
  rows: CategoryRow[]
  order: string[]
  reordered: boolean
  icons: Record<Id, string>
  archived: Record<Id, boolean>
  adding: Record<CategoryRow['type'], string>
  offered: string[]
  fromDefaults: boolean
}
export type AccountsForm = {
  rows: AccountRow[]
  extraCurrencyIds: Id[]
  mainCurrencyId: Id | null
  currencies: Record<Id, Id>
  icons: Record<Id, string>
  balances: Record<Id, string>
  hidden: Record<Id, boolean>
  considered: Id[]
  notes: Record<Id, string>
  conflicts: MergeConflict[]
  // the user's accounts when the form was last written: one that appeared since (an import
  // finished before the reload) is offered the row of its name, like an import seen live
  knownAccounts?: Id[]
  // the UI language the balances were typed in
  locale?: string
}
// amounts typed for one budget's period, in the UI language they were typed in
export type PlanForm = { budgetId: Id; period?: string; locale?: string; amounts: Record<Id, string> }
export type Day0Forms = { categories?: CategoriesForm; accounts?: AccountsForm; plan?: PlanForm }
// The notifications step has several writes, each under its own key: a key never moves between them.
export type NotificationsOp = 'handoff' | 'skipped' | 'done' | 'turnOn'
export type Day0Draft = {
  // the Idempotency-Key of a step's submit, minted on its first Continue and kept until the
  // server answers it, so a retry after a lost response is answered as a replay
  keys: Partial<Record<Day0Step, string>>
  notificationKeys?: Partial<Record<NotificationsOp, string>>
  // the rows last submitted by saveAccounts; a reload seeds the form from them to keep their keys
  rows: AccountRow[]
  // icons picked for existing accounts in the last submit, so a retry keeps them
  accountIcons?: Record<Id, string>
  extraCurrencyIds: Id[]
  mainCurrencyId: Id | null
  // the categories last submitted by saveCategories, so a retry after a failure reseeds the form with the same keys
  categoryRows: CategoryRow[]
  // icons picked for existing categories in the last submit, so a retry keeps them
  categoryIcons?: Record<Id, string>
  // set once the user reorders categories: existing category ids and row keys, both groups in display order
  categoryOrder: string[]
  // catalogue keys of the defaults the first submit offered, kept across retries for the analytics event
  offeredDefaults?: string[]
  // the budget an import's finalisation, the categories or the accounts step answered with; the plan step plans it
  budgetId: Id | null
  // unsaved forms, written on every change and dropped once their step is answered
  forms?: Day0Forms
}

export function emptyDraft(): Day0Draft {
  return {
    keys: {},
    rows: [],
    extraCurrencyIds: [],
    mainCurrencyId: null,
    categoryRows: [],
    categoryOrder: [],
    budgetId: null,
  }
}

const STEPS: Day0Step[] = ['categories', 'accounts', 'plan']
const NOTIFICATIONS_OPS: NotificationsOp[] = ['handoff', 'skipped', 'done', 'turnOn']

const STORAGE_PREFIX = 'econumo-day0:'
const storageKey = (userId: Id) => `${STORAGE_PREFIX}${userId}`

const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)
const strings = (v: unknown): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [])
function entries<T>(v: unknown, keep: (x: unknown) => x is T): Record<string, T> {
  return isRecord(v) ? Object.fromEntries(Object.entries(v).filter((e): e is [string, T] => keep(e[1]))) : {}
}
const isString = (x: unknown): x is string => typeof x === 'string'
const isBool = (x: unknown): x is boolean => typeof x === 'boolean'
const rowsOf = <T extends { key: string }>(v: unknown): T[] =>
  Array.isArray(v) ? (v.filter((r) => isRecord(r) && typeof r.key === 'string' && typeof r.name === 'string') as T[]) : []

// A slot of the wrong shape (another build, a hand edit) is dropped, so the step starts afresh.
function readForms(v: unknown): Day0Forms | undefined {
  if (!isRecord(v)) return undefined
  const out: Day0Forms = {}
  const c = v.categories
  if (isRecord(c) && Array.isArray(c.rows)) {
    const adding = isRecord(c.adding) ? c.adding : {}
    out.categories = {
      rows: rowsOf<CategoryRow>(c.rows),
      order: strings(c.order),
      reordered: c.reordered === true,
      icons: entries(c.icons, isString),
      archived: entries(c.archived, isBool),
      adding: { expense: isString(adding.expense) ? adding.expense : '', income: isString(adding.income) ? adding.income : '' },
      offered: strings(c.offered),
      fromDefaults: c.fromDefaults === true,
    }
  }
  const a = v.accounts
  if (isRecord(a) && Array.isArray(a.rows)) {
    out.accounts = {
      rows: rowsOf<AccountRow>(a.rows).filter((r) => typeof r.balance === 'string' && typeof r.currencyId === 'string'),
      extraCurrencyIds: strings(a.extraCurrencyIds),
      mainCurrencyId: isString(a.mainCurrencyId) ? a.mainCurrencyId : null,
      currencies: entries(a.currencies, isString),
      icons: entries(a.icons, isString),
      balances: entries(a.balances, isString),
      hidden: entries(a.hidden, isBool),
      considered: strings(a.considered),
      notes: entries(a.notes, isString),
      ...(Array.isArray(a.knownAccounts) ? { knownAccounts: strings(a.knownAccounts) } : {}),
      ...(isString(a.locale) ? { locale: a.locale } : {}),
      conflicts: Array.isArray(a.conflicts)
        ? (a.conflicts.filter(
            (x) => isRecord(x) && isString(x.accountId) && (x.field === 'currency' || x.field === 'balance') && isString(x.typed) && isString(x.imported),
          ) as MergeConflict[])
        : [],
    }
  }
  const p = v.plan
  if (isRecord(p) && isString(p.budgetId)) {
    out.plan = {
      budgetId: p.budgetId,
      ...(isString(p.period) ? { period: p.period } : {}),
      ...(isString(p.locale) ? { locale: p.locale } : {}),
      amounts: entries(p.amounts, isString),
    }
  }
  return out
}

// A row stored without flags keeps only unambiguous evidence: a hand-picked icon and a non-zero
// balance. A "0" may be a blank the submit turned into zero, and a currency may be the prefilled
// one, so both are left for the user to choose when an import disagrees.
export function withEditFlags(row: AccountRow): AccountRow {
  if (row.accountId || row.edited) return row
  const edited: NonNullable<AccountRow['edited']> = { currency: 'ambiguous' }
  if (row.iconPicked) edited.icon = true
  const balance = typeof row.balance === 'string' ? row.balance.trim() : ''
  if (balance !== '') edited.balance = Number(balance) === 0 ? 'ambiguous' : true
  return { ...row, edited }
}

export function loadDraft(userId: Id): Day0Draft | null {
  try {
    const raw = localStorage.getItem(storageKey(userId))
    if (!raw) {
      return null
    }
    const parsed = JSON.parse(raw) as (Partial<Day0Draft> & { ops?: unknown }) | null
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return null
    }
    // A draft written before the keys holds `ops`, operation ids sent in the body that no
    // server reads any more: they are dropped. The server never runs a done step twice.
    const { ops: _legacy, ...rest } = parsed
    const keys: Day0Draft['keys'] = {}
    const stored = typeof rest.keys === 'object' && rest.keys !== null ? (rest.keys as Record<string, unknown>) : {}
    for (const step of STEPS) {
      const key = stored[step]
      if (typeof key === 'string') keys[step] = key
    }
    const notificationKeys: NonNullable<Day0Draft['notificationKeys']> = {}
    const storedOps = typeof rest.notificationKeys === 'object' && rest.notificationKeys !== null ? (rest.notificationKeys as Record<string, unknown>) : {}
    for (const op of NOTIFICATIONS_OPS) {
      const key = storedOps[op]
      if (typeof key === 'string') notificationKeys[op] = key
    }
    const rows = Array.isArray(rest.rows) ? rest.rows.map(withEditFlags) : []
    return { ...emptyDraft(), ...rest, rows, keys, notificationKeys, forms: readForms(rest.forms) }
  } catch {
    return null
  }
}

export function saveDraft(userId: Id, draft: Day0Draft): void {
  try {
    localStorage.setItem(storageKey(userId), JSON.stringify(draft))
  } catch {
    // storage unavailable: a retry after a reload mints a fresh key; the server still never runs a done step twice
  }
}

// Writes one step's form into the stored draft as it stands now, so the keys and answers other
// writers keep in it are never overwritten with an older copy.
export function saveForm<S extends keyof Day0Forms>(userId: Id, step: S, form: Day0Forms[S]): void {
  const draft = loadDraft(userId) ?? emptyDraft()
  draft.forms = { ...draft.forms, [step]: form }
  saveDraft(userId, draft)
}

// Every user's onboarding progress on this browser, for a sign-out.
export function clearAllDrafts(): void {
  try {
    const keys: string[] = []
    for (let i = 0; i < localStorage.length; i++) {
      const key = localStorage.key(i)
      if (key?.startsWith(STORAGE_PREFIX)) keys.push(key)
    }
    keys.forEach((key) => localStorage.removeItem(key))
  } catch {
    // nothing stored to clear
  }
}

const finishedKey = (userId: Id) => `econumo-onboarded:${userId}`

// Onboarding completed: the progress goes, and a marker tells another tab still showing the
// form not to write it back. It holds no data, so a sign-out leaves it.
export function finishDraft(userId: Id): void {
  clearDraft(userId)
  try {
    if (localStorage.getItem(finishedKey(userId)) === null) localStorage.setItem(finishedKey(userId), '1')
  } catch {
    // storage unavailable: nothing is kept to write back over either
  }
}

export function isDraftFinished(userId: Id): boolean {
  try {
    return localStorage.getItem(finishedKey(userId)) !== null
  } catch {
    return false
  }
}

export function clearDraft(userId: Id): void {
  try {
    localStorage.removeItem(storageKey(userId))
  } catch {
    // nothing stored to clear
  }
}
