import type { Id } from '@/api/types'
import { canWriteToAccount } from '@/features/connections/shared'
import type { ViewTransaction } from './useAccountTransactions'

export function canTouchTransaction(tx: ViewTransaction, canWrite: boolean, meId: Id | undefined): boolean {
  if (!canWrite) {
    return false
  }
  if (tx.type === 'transfer') {
    // a transfer is in both accounts' books, so it takes write access to both;
    // a leg on an account the caller can't see stays untouchable. A row with NO
    // recipient at all (stored before the server required one, #261) is broken
    // rather than hidden and must stay deletable
    if (!tx.account || !canWriteToAccount(tx.account, meId)) return false
    return tx.accountRecipientId === null || (!!tx.accountRecipient && canWriteToAccount(tx.accountRecipient, meId))
  }
  return true
}
