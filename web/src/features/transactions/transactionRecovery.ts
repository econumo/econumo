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
  // an edited recipient amount is in the form's recipient's currency
  if (edited.has('amountRecipient') && saved.accountRecipientId !== form.accountRecipientId) return false
  return matchesOnEdited(edited, buildPayload(form), saved, {
    amount: amountError(form.amount, true) === null,
    amountRecipient: amountError(form.amountRecipient, false) === null,
  })
}

// A same-currency transfer's recipient amount has no field of its own: it
// follows the amount, so the saved one must not outlive an edited amount. A
// cross-currency one is the user's to correct and keeps the saved value
// unless they edited it, or changed the accounts or the type: the account
// handlers re-derive the recipient amount without marking it edited, and the
// saved one belongs to the old pair's currency, so the form's value (the one
// the user saw) goes on top, but only while the merged transfer has the
// form's pair: a pair another editor changed meanwhile needs a new amount.
export function transactionOverlay(
  form: TransactionFormState,
  saved: TransactionDto,
  edited: ReadonlySet<string>,
  accounts: AccountDto[],
): Partial<TransactionFormState> {
  const overlay = editedOverlay(edited, form, saved)
  const type = overlay.type ?? saved.type
  if (type !== 'transfer') return overlay
  const from = accounts.find((a) => a.id === (overlay.accountId ?? saved.accountId))
  const to = accounts.find((a) => a.id === (overlay.accountRecipientId ?? saved.accountRecipientId))
  if (edited.has('amountRecipient')) {
    // typed for the form's recipient: a recipient another editor changed meanwhile needs a new one
    if (to?.id !== form.accountRecipientId) overlay.amountRecipient = ''
    return overlay
  }
  if (from && to && from.currency.id === to.currency.id) {
    overlay.amountRecipient = ''
  } else if (edited.has('accountId') || edited.has('accountRecipientId') || edited.has('type')) {
    const samePair = from?.id === form.accountId && to?.id === form.accountRecipientId
    overlay.amountRecipient = samePair ? form.amountRecipient : ''
  }
  return overlay
}
