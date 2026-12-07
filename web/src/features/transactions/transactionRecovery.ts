import * as transactionApi from '@/api/transaction'
import type { TransactionDto } from '@/api/dto/transaction'
import { editedOverlay, matchesOnEdited } from '@/lib/keptKeyRecovery'
import { amountError, buildPayload, type TransactionFormState } from './useTransactionForm'

// Every account the user can read, hidden folders included, straight from the
// server: the local store fills in the background and may not hold the row yet.
export async function findSavedTransaction(id: string): Promise<TransactionDto | undefined> {
  const list = await transactionApi.getAccountTransactionList()
  const row = list.items.find((item) => item.id === id)
  if (!row) return undefined
  const { authorId, ...rest } = row
  return { ...rest, author: list.authors.find((u) => u.id === authorId) ?? { id: authorId, name: '', avatar: '' } }
}

export function transactionMatches(form: TransactionFormState, saved: TransactionDto, edited: ReadonlySet<string>): boolean {
  return matchesOnEdited(edited, buildPayload(form), saved, {
    amount: amountError(form.amount, true) === null,
    amountRecipient: amountError(form.amountRecipient, false) === null,
  })
}

export function transactionOverlay(form: TransactionFormState, saved: TransactionDto, edited: ReadonlySet<string>): Partial<TransactionFormState> {
  return editedOverlay(edited, form, saved)
}
