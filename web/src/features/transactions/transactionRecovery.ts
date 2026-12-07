import * as transactionApi from '@/api/transaction'
import type { AccountDto } from '@/api/dto/account'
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

// A same-currency transfer's recipient amount has no field of its own: it
// follows the amount, so the saved one must not outlive an edited amount. A
// cross-currency one is the user's to correct and keeps the saved value
// unless they edited it.
export function transactionOverlay(
  form: TransactionFormState,
  saved: TransactionDto,
  edited: ReadonlySet<string>,
  accounts: AccountDto[],
): Partial<TransactionFormState> {
  const overlay = editedOverlay(edited, form, saved)
  const type = overlay.type ?? saved.type
  const from = accounts.find((a) => a.id === (overlay.accountId ?? saved.accountId))
  const to = accounts.find((a) => a.id === (overlay.accountRecipientId ?? saved.accountRecipientId))
  if (type === 'transfer' && !edited.has('amountRecipient') && from && to && from.currency.id === to.currency.id) {
    overlay.amountRecipient = ''
  }
  return overlay
}
