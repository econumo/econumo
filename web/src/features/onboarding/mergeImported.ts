import type { Id } from '@/api/types'
import { cmp } from '@/lib/decimal'
import type { AccountRow } from './draft'

export interface ImportedAccount {
  id: Id
  name: string
  balance: string
  currencyId: Id
  icon: string
}

// typed and imported: currency ids, or balances as decimals
export interface MergeConflict {
  accountId: Id
  field: 'currency' | 'balance'
  typed: string
  imported: string
}

export interface MergeResult {
  rows: AccountRow[]
  merged: Id[]
  // as typed, for the account's balance input
  balanceEdits: Record<Id, string>
  iconEdits: Record<Id, string>
  // the imported balance, for each account whose typed balance differs from it
  notes: Record<Id, string>
  conflicts: MergeConflict[]
}

// locale-independent: under a Turkish locale `I` folds to dotless `ı`, and the same name would not match
const nameKey = (name: string) => name.trim().toLowerCase()

const differs = (a: string, b: string) => {
  try {
    return cmp(a, b) !== 0
  } catch {
    return a !== b
  }
}

// An account an import created during this session takes over the unsaved row of its name, so
// the user never ends up with both. Only what the user typed or picked on the row is carried:
// a typed balance wins over the imported one, and a currency is never chosen for them, since
// moving an account to another currency converts nothing.
export function mergeImportedAccounts(
  rows: AccountRow[],
  imported: ImportedAccount[],
  parse: (raw: string) => string | null = (raw) => raw.trim(),
): MergeResult {
  const out: MergeResult = { rows: [], merged: [], balanceEdits: {}, iconEdits: {}, notes: {}, conflicts: [] }
  const taken = new Set<Id>()
  for (const row of rows) {
    const account = row.accountId ? undefined : imported.find((a) => !taken.has(a.id) && nameKey(a.name) === nameKey(row.name))
    if (!account) {
      out.rows.push(row)
      continue
    }
    taken.add(account.id)
    out.merged.push(account.id)
    const edited = row.edited ?? {}

    const raw = row.balance.trim()
    if (edited.balance && raw !== '') {
      const typed = parse(row.balance)
      if (typed === null) {
        // kept as typed: the account's balance input shows it as unreadable
        if (edited.balance === true) out.balanceEdits[account.id] = row.balance
      } else if (differs(typed, account.balance)) {
        if (edited.balance === true) {
          out.balanceEdits[account.id] = row.balance
          out.notes[account.id] = account.balance
        } else {
          out.conflicts.push({ accountId: account.id, field: 'balance', typed, imported: account.balance })
        }
      }
    }

    if (edited.currency && row.currencyId !== '' && row.currencyId !== account.currencyId) {
      out.conflicts.push({ accountId: account.id, field: 'currency', typed: row.currencyId, imported: account.currencyId })
    }

    if (edited.icon && row.icon !== account.icon) out.iconEdits[account.id] = row.icon
  }
  return out
}
