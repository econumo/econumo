import type { Id } from '../types'
import type { UserDto } from './user'
import type { AccountDto } from './account'

export type TransactionType = 'expense' | 'income' | 'transfer'

export interface CreateTransactionDto {
  id: Id
  type: TransactionType
  accountId: Id
  accountRecipientId: Id | null
  amount: string
  amountRecipient: string | null
  categoryId: Id | null
  description: string
  payeeId: Id | null
  tagId: Id | null
  /** FULL REPLACEMENT set on every write: the server overwrites the stored
   *  labels with exactly these ids, so an edit that omits an attached id
   *  detaches it. Required (never optional) so no write path can forget it.
   *  Always [] for a transfer — transfers carry no classification. */
  labelIds: Id[]
  date: string
}

/** A transaction as a nested create sends it: the server mints the id. */
export type TransactionBodyDto = Omit<CreateTransactionDto, 'id'>

export interface TransactionDto extends CreateTransactionDto {
  author: UserDto
  /** the recurring template this transaction was posted from; null when hand-entered.
      Server-owned provenance — create/update never accept it. */
  recurringId: Id | null
  /** 1 when at least one import link points at this transaction (server-owned; 0/1 like isArchived). */
  isImported: 0 | 1
  /** 1 while an import link says the AI set the category and payee (server-owned; 0/1). */
  isAiAssigned: 0 | 1
  /** Position within the day on accountId / accountRecipientId: fractional
      keys compared as text, the higher listed first. Server-owned; absent from
      a server that predates them. */
  sortKey?: string
  recipientSortKey?: string | null
}

/** A transaction as kept in IndexedDB: the author is stored as an id and
 *  re-resolved from the bucket's `authors` when the list is assembled. */
export type StoredTransaction = Omit<TransactionDto, 'author'> & { authorId: string }

export interface AccountTransactionListDto {
  /** account id -> revision; accounts the caller cannot access are absent */
  revisions: Record<string, number>
  items: StoredTransaction[]
  authors: UserDto[]
}

// Prefill data for the transaction/recurring dialogs: accepts enriched view
// rows (e.g. ViewTransaction) whose author lookup may not have resolved yet,
// without requiring dialogs to fabricate one.
export interface TransactionPrefill extends Omit<TransactionDto, 'author'> {
  author?: UserDto
}

export interface TransactionItemDto {
  item: TransactionDto
  accounts: AccountDto[]
}

export interface MoveTransactionDto {
  id: Id
  /** the account page the row was dragged on; only its side's order changes */
  accountId: Id
  /** the day the page showed it on, Y-m-d; the server refuses the move if it is stored elsewhere now */
  fromDate: string
  /** the day dropped into, Y-m-d */
  date: string
  /** the transaction now directly above it on that account; null = top of the day */
  aboveId: Id | null
}

export interface MoveTransactionResultDto {
  /** the moved transaction, plus any neighbour whose tied key was split */
  items: TransactionDto[]
  accounts: AccountDto[]
}
