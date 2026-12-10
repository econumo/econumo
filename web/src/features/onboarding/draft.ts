import type { Id } from '@/api/types'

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

const storageKey = (userId: Id) => `econumo-day0:${userId}`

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
    return { ...emptyDraft(), ...rest, rows, keys, notificationKeys }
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

export function clearDraft(userId: Id): void {
  try {
    localStorage.removeItem(storageKey(userId))
  } catch {
    // nothing stored to clear
  }
}
