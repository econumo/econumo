import type { ImportPendingTransactionDto } from '@/api/dto/imports'
import type { Id } from '@/api/types'
import { add } from '@/lib/decimal'

export const PENDING_CARD_ROWS = 5

export function pendingForAccount(items: ImportPendingTransactionDto[] | undefined, accountId: Id): ImportPendingTransactionDto[] {
  return (items ?? []).filter((row) => row.accountId === accountId)
}

export function accountIdsWithPending(items: ImportPendingTransactionDto[] | undefined): Set<Id> {
  return new Set((items ?? []).map((row) => row.accountId))
}

export type PendingHint = { kind: 'sum'; amount: string } | { kind: 'count'; count: number }

// holds in another currency have no rate here, so a mixed set is counted, never summed
export function pendingHint(rows: ImportPendingTransactionDto[], accountCurrencyCode: string): PendingHint | null {
  if (rows.length === 0) return null
  if (rows.some((row) => row.currency !== accountCurrencyCode)) return { kind: 'count', count: rows.length }
  return { kind: 'sum', amount: rows.reduce((sum, row) => add(sum, row.amount), '0') }
}

// the stalest mapping decides how fresh the whole card can claim to be
export function oldestCheckedAt(rows: ImportPendingTransactionDto[]): string {
  let oldest = ''
  for (const row of rows) {
    if (row.checkedAt !== '' && (oldest === '' || row.checkedAt < oldest)) oldest = row.checkedAt
  }
  return oldest
}

// two users can connect bridges of the same name to one shared account, so names cannot
// tell sources apart
export function showsSourceNames(rows: ImportPendingTransactionDto[]): boolean {
  return new Set(rows.map((row) => row.sourceId)).size > 1
}

const EXPANDED_KEY = 'econumo.pendingExpanded'

// the Show all / Show fewer choice is kept per device, for every account
export function pendingExpanded(): boolean {
  try {
    return localStorage.getItem(EXPANDED_KEY) === '1'
  } catch {
    return false
  }
}

export function rememberPendingExpanded(all: boolean): void {
  try {
    if (all) localStorage.setItem(EXPANDED_KEY, '1')
    else localStorage.removeItem(EXPANDED_KEY)
  } catch {
    // a private window may refuse storage; the choice then lasts until the page closes
  }
}

// once per page load: the event measures whether people meet holds at all, not how often
let pendingShown = false

export function firstPendingShow(): boolean {
  if (pendingShown) return false
  pendingShown = true
  return true
}

export function __resetPendingShownForTests() {
  pendingShown = false
}
