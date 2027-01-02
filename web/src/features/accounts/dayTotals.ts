import type { DailyListEntry } from '@/features/transactions/useAccountTransactions'
import { add } from '@/lib/decimal'

export interface DayTotal {
  spent: string
  received: string
}

/**
 * What each listed day's rows spent and received, kept apart so that a payday does not hide its
 * spending. A transfer is neither, and a dimmed row (unposted or future) has not happened yet.
 * A day with nothing to count gets no entry.
 */
export function dayTotals(entries: DailyListEntry[]): Map<string, DayTotal> {
  const totals = new Map<string, DayTotal>()
  let day = ''
  for (const entry of entries) {
    if (entry.kind === 'separator') {
      day = entry.day
      continue
    }
    const tx = entry.transaction
    if (tx.type === 'transfer' || tx.recurring || tx.isInFuture) continue
    const { spent, received } = totals.get(day) ?? { spent: '0', received: '0' }
    totals.set(day, tx.type === 'expense' ? { spent: add(spent, tx.amount), received } : { spent, received: add(received, tx.amount) })
  }
  return totals
}
