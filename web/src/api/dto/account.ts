import type { Id } from '../types'
import type { UserDto } from './user'
import type { CurrencyDto } from './currency'
import type { TransactionDto } from './transaction'

export type AccountRole = 'admin' | 'user' | 'guest'

export interface AccountAccessDto {
  user: UserDto
  role: AccountRole
  isAccepted: 0 | 1
}

export interface AccountDto {
  id: Id
  owner: UserDto
  folderId: Id | null
  name: string
  position: number
  /** the place among the user's accounts and apps, opaque; "" for a pending invite, absent in a list saved by an earlier build */
  sortKey?: string
  currency: CurrencyDto
  /** decimal string (wire format, kept verbatim) */
  balance: string
  /** @deprecated always 0 */
  type: number
  /** absent from older servers */
  kind?: string
  /** decimal string, null when unset; absent from older servers */
  negativeLimit?: string | null
  icon: string
  sharedAccess: AccountAccessDto[]
  /** moves by 1 per committed change to the account's transactions; absent on older servers */
  transactionsRevision?: number
  // how many rows get-account-transaction-list returns for it; absent from older servers
  transactionsCount?: number
}

export interface AccountItemDto {
  item: AccountDto
  /** opening-balance / correction transaction, when the backend wrote one */
  transaction: CorrectionDto | null
}

/** The correction's wire shape lacks the list's provenance fields; a correction never has any. */
export type CorrectionDto = Omit<TransactionDto, 'labelIds' | 'recurringId' | 'isImported' | 'isAiAssigned'>
